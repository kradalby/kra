// Package promrules writes Prometheus alert rules from Go and checks them
// against the metrics a service exports, so a renamed metric fails the
// service's own go test instead of silencing an alert in production.
//
// It is its own module so a service importing it takes on only a YAML
// library, not kra's dependencies.
package promrules

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"
)

// Job is the placeholder every selector carries; Bind swaps in the fleet's
// scrape job, so one host's series never answer for another's.
const Job = `job="$job"`

type Rule struct {
	Alert       string            `yaml:"alert"`
	Expr        string            `yaml:"expr"`
	For         string            `yaml:"for,omitempty"`
	Labels      map[string]string `yaml:"labels"`
	Annotations map[string]string `yaml:"annotations"`
}

type Group struct {
	Name  string `yaml:"name"`
	Rules []Rule `yaml:"rules"`
}

func Severity(s string) map[string]string { return map[string]string{"severity": s} }

func About(summary, description string) map[string]string {
	return map[string]string{"summary": summary, "description": description}
}

// Bind names the group after the scrape job and puts it in every selector.
func Bind(name, scrapeJob string, rules []Rule) Group {
	g := Group{Name: name + "/" + scrapeJob}
	for _, r := range rules {
		r.Expr = strings.ReplaceAll(r.Expr, Job, fmt.Sprintf("job=%q", scrapeJob))
		g.Rules = append(g.Rules, r)
	}

	return g
}

// Write prints a rules file for services.prometheus.ruleFiles.
func Write(w io.Writer, groups ...Group) error {
	b, err := yaml.Marshal(struct {
		Groups []Group `yaml:"groups"`
	}{groups})
	if err != nil {
		return fmt.Errorf("marshal rules: %w", err)
	}

	_, err = w.Write(b)
	if err != nil {
		return fmt.Errorf("write rules: %w", err)
	}

	return nil
}

var (
	// Label lists, matchers, ranges, strings and numbers hold no metric names.
	groupingRe = regexp.MustCompile(`\b(?:by|without|on|ignoring)\s*\([^)]*\)`)
	noiseRe    = regexp.MustCompile(`\[[^\]]*\]|\{[^}]*\}|"[^"]*"|\b\d[\w.]*`)
	identRe    = regexp.MustCompile(`[a-zA-Z_:][a-zA-Z0-9_:]*`)
	keywords   = map[string]bool{
		"and": true, "or": true, "unless": true, "offset": true, "bool": true,
		"sum": true, "min": true, "max": true, "avg": true, "count": true,
	}
)

// MetricsIn returns the metric names a PromQL expression selects.
func MetricsIn(expr string) []string {
	clean := noiseRe.ReplaceAllString(groupingRe.ReplaceAllString(expr, " "), " ")

	var out []string

	for _, loc := range identRe.FindAllStringIndex(clean, -1) {
		name := clean[loc[0]:loc[1]]
		if keywords[name] || (loc[1] < len(clean) && clean[loc[1]] == '(') {
			continue
		}

		out = append(out, name)
	}

	return out
}

// External metrics come from Prometheus or a probe, not the service.
var External = map[string]bool{"up": true, "probe_success": true}

// Declared returns the metric names spelled as "<prefix>..." string literals
// in the non-test Go files under root, skipping skip (the generator, whose own
// queries would vouch for themselves).
func Declared(tb testing.TB, root, prefix, skip string) map[string]bool {
	tb.Helper()

	lit := regexp.MustCompile(`"` + regexp.QuoteMeta(prefix) + `[a-z0-9_]+"`)
	out := map[string]bool{}

	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if d.IsDir() {
			if path != root && (strings.HasPrefix(d.Name(), ".") || d.Name() == "vendor" || path == skip) {
				return filepath.SkipDir
			}

			return nil
		}

		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}

		src, err := os.ReadFile(path) //nolint:gosec // the repo's own sources
		if err != nil {
			return err
		}

		for _, m := range lit.FindAllString(string(src), -1) {
			out[strings.Trim(m, `"`)] = true
		}

		return nil
	})
	if err != nil {
		tb.Fatal(err)
	}

	if len(out) == 0 {
		tb.Fatalf("no %s metric found under %s: the scan is broken", prefix, root)
	}

	return out
}

// Check fails t for a rule on a metric the service does not export or a
// selector without the job: either way the alert can never fire right.
func Check(tb testing.TB, declared map[string]bool, rules []Rule) {
	tb.Helper()

	for _, r := range rules {
		metrics := MetricsIn(r.Expr)
		if len(metrics) == 0 {
			tb.Errorf("%s: no metric in %s", r.Alert, r.Expr)
		}

		for _, m := range metrics {
			if !declared[m] && !declared[histogramBase(m)] && !External[m] {
				tb.Errorf("%s queries %q, which the service does not export", r.Alert, m)
			}

			// Word-bounded both ways: up must not count oci_usage_up's selectors.
			all := regexp.MustCompile(`\b`+m+`\b`).FindAllString(r.Expr, -1)
			scoped := regexp.MustCompile(`\b`+m+`\{`+regexp.QuoteMeta(Job)).FindAllString(r.Expr, -1)

			if len(all) != len(scoped) {
				tb.Errorf("%s selects %s without %s: %s", r.Alert, m, Job, r.Expr)
			}
		}
	}
}

// histogramBase strips the series suffixes Prometheus derives from a
// histogram, which are queried but never declared.
func histogramBase(metric string) string {
	for _, suffix := range []string{"_bucket", "_sum", "_count"} {
		if base, ok := strings.CutSuffix(metric, suffix); ok {
			return base
		}
	}

	return metric
}

// Charted fails tb for a rule on a metric no dashboard expression reads:
// whoever is paged opens the dashboard to see what fired.
func Charted(tb testing.TB, exprs []string, rules []Rule) {
	tb.Helper()

	charted := map[string]bool{}
	for _, e := range exprs {
		for _, m := range MetricsIn(e) {
			charted[m] = true
		}
	}

	for _, r := range rules {
		for _, m := range MetricsIn(r.Expr) {
			if !charted[m] {
				tb.Errorf("%s watches %s, which no panel charts", r.Alert, m)
			}
		}
	}
}

// Rose is true when counter went up within window. increase() misses a
// series born at 1 (a failure before the first scrape) and a restart that
// lands on 1 again, so a series or process younger than the window counts
// when above 0. Age is judged over a whole window, not one instant, so a
// scrape gap shorter than window does not make an old series look new.
// counter carries its own selector, including Job.
func Rose(counter string, window time.Duration) string {
	w := strconv.Itoa(int(window.Minutes())) + "m"

	return `increase(` + counter + `[` + w + `]) > 0 or (` +
		counter + ` > 0 unless last_over_time(` + counter + `[` + w + `] offset ` + w + `)) or (` +
		counter + ` > 0 and on(job, instance) time() - process_start_time_seconds{` + Job + `} < ` +
		strconv.Itoa(int(window.Seconds())) + `)`
}

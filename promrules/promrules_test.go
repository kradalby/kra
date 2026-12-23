package promrules

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestMetricsIn(t *testing.T) {
	for expr, want := range map[string][]string{
		`histogram_quantile(0.95, sum by (le) (rate(x_bucket{job="$job"}[1h])))`: {"x_bucket"},
		`time() - ghdl_last_success_timestamp{job="$job"} > 36 * 3600`:           {"ghdl_last_success_timestamp"},
		`absent(a{job="$job"}) and on() up{job="$job"} == 1`:                     {"a", "up"},
	} {
		if got := MetricsIn(expr); !slices.Equal(got, want) {
			t.Errorf("MetricsIn(%s) = %v, want %v", expr, got, want)
		}
	}
}

func TestBind(t *testing.T) {
	g := Bind("ghdl", "ghdl-beta", []Rule{{Alert: "A", Expr: `up{` + Job + `} == 0`}})
	if g.Name != "ghdl/ghdl-beta" || g.Rules[0].Expr != `up{job="ghdl-beta"} == 0` {
		t.Errorf("Bind = %+v", g)
	}
}

func TestRoseIsJobScoped(t *testing.T) {
	expr := Rose(`x_total{`+Job+`}`, time.Hour)
	if !strings.Contains(expr, `[60m]`) || !strings.Contains(expr, `< 3600`) {
		t.Errorf("Rose = %s", expr)
	}
	// An instant offset reads a scrape gap as a new series.
	if !strings.Contains(expr, `unless last_over_time(x_total{`+Job+`}[60m] offset 60m)`) {
		t.Errorf("Rose judges age at one instant: %s", expr)
	}

	Check(t, map[string]bool{"x_total": true, "process_start_time_seconds": true},
		[]Rule{{Alert: "A", Expr: expr}})
}

func TestHistogramBase(t *testing.T) {
	Check(t, map[string]bool{"x_seconds": true},
		[]Rule{{Alert: "A", Expr: `histogram_quantile(0.9, rate(x_seconds_bucket{` + Job + `}[5m])) > 1`}})
}

// recorder counts failures instead of failing the real test.
type recorder struct {
	testing.TB
	errs []string
}

func (r *recorder) Errorf(format string, args ...any) {
	r.errs = append(r.errs, fmt.Sprintf(format, args...))
}

func TestCheckRejects(t *testing.T) {
	for name, expr := range map[string]string{
		"renamed metric": `gone_total{` + Job + `} > 0`,
		"no job":         `x_total > 0`,
		// up's own selector is unscoped; oci_usage_up's must not vouch for it.
		"suffix match": `x_up{` + Job + `} and on() up == 1`,
	} {
		r := &recorder{TB: t}
		Check(r, map[string]bool{"x_total": true, "x_up": true}, []Rule{{Alert: "A", Expr: expr}})
		if len(r.errs) == 0 {
			t.Errorf("%s: Check accepted %s", name, expr)
		}
	}

	r := &recorder{TB: t}
	Charted(r, []string{`y{` + Job + `}`}, []Rule{{Alert: "A", Expr: `x_total{` + Job + `} > 0`}})
	if len(r.errs) == 0 {
		t.Error("Charted accepted an uncharted metric")
	}
}

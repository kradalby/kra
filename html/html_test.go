package html

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/chasefleming/elem-go"

	"github.com/stretchr/testify/require"

	"github.com/kradalby/kra/data"
	"github.com/kradalby/kra/golden"
	"github.com/kradalby/kra/seo"
)

func TestGravatar(t *testing.T) {
	img := Gravatar(200)
	rendered := img.Render()

	if !strings.Contains(rendered, "gravatar.com/avatar/") {
		t.Error("Gravatar should contain gravatar.com URL")
	}
	if !strings.Contains(rendered, "s=200") {
		t.Error("Gravatar should contain size parameter")
	}
	if !strings.Contains(rendered, "<img") {
		t.Error("Gravatar should render an img tag")
	}
}

func TestAlink(t *testing.T) {
	link := Alink("https://example.com", "Example")
	rendered := link.Render()

	if !strings.Contains(rendered, `href="https://example.com"`) {
		t.Errorf("Alink should contain href, got: %s", rendered)
	}
	if !strings.Contains(rendered, "Example") {
		t.Errorf("Alink should contain text, got: %s", rendered)
	}
	if !strings.Contains(rendered, "<a") {
		t.Errorf("Alink should render an anchor tag, got: %s", rendered)
	}
}

func TestLinkElem(t *testing.T) {
	inner := Gravatar(48)
	link := LinkElem("https://example.com", inner)
	rendered := link.Render()

	if !strings.Contains(rendered, `href="https://example.com"`) {
		t.Errorf("LinkElem should contain href, got: %s", rendered)
	}
	if !strings.Contains(rendered, "<img") {
		t.Errorf("LinkElem should contain the inner element, got: %s", rendered)
	}
}

func TestSalaryRowsEmpty(t *testing.T) {
	rows := SalaryRows(data.Salaries{})
	if len(rows) != 0 {
		t.Errorf("SalaryRows with empty input should return 0 rows, got %d", len(rows))
	}
}

func TestSalaryRowsPopulated(t *testing.T) {
	salaries := data.Salaries{
		{
			Title:     "Engineer",
			StartDate: "2020-01-01",
			EndDate:   "2021-01-01",
			HowILeft:  "quit",
			Salary:    "EUR 100000",
			Note:      "test note",
		},
		{
			Title:     "Senior Engineer",
			StartDate: "2021-01-01",
			EndDate:   "current",
			HowILeft:  "N/A",
			Salary:    "EUR 150000",
			Note:      "",
		},
	}

	rows := SalaryRows(salaries)
	if len(rows) != 2 {
		t.Errorf("SalaryRows should return 2 rows, got %d", len(rows))
	}

	rendered := rows[0].Render()
	if !strings.Contains(rendered, "Engineer") {
		t.Errorf("first row should contain title, got: %s", rendered)
	}
	if !strings.Contains(rendered, "EUR 100000") {
		t.Errorf("first row should contain salary, got: %s", rendered)
	}
	if !strings.Contains(rendered, "<tr") {
		t.Errorf("row should be a table row, got: %s", rendered)
	}
}

// The footer's year would make the files go stale every January.
func TestPages(t *testing.T) {
	year := "© " + strconv.Itoa(time.Now().Year())

	for name, page := range map[string]func() (*elem.Element, error){
		"home":  Home,
		"about": About,
	} {
		t.Run(name, func(t *testing.T) {
			p, err := page()
			require.NoError(t, err)
			golden.HTML(t, name, strings.ReplaceAll(p.Render(), year, "© YEAR"))
		})
	}
}

func TestSalaryPage(t *testing.T) {
	page, err := Salary()
	if err != nil {
		t.Fatalf("Salary() returned error: %v", err)
	}

	rendered := page.Render()

	checks := []string{
		"<html",
		"Salary transparency",
		"<table",
		"<thead",
		"<tbody",
		"Title",
		"Start date",
		"End date",
	}

	for _, check := range checks {
		if !strings.Contains(rendered, check) {
			t.Errorf("Salary page should contain %q", check)
		}
	}
}

func TestPageBase(t *testing.T) {
	page, err := PageBase(seo.Meta{Title: "Test"})
	require.NoError(t, err)

	rendered := page.Render()

	if !strings.Contains(rendered, "<nav") {
		t.Error("PageBase should include nav")
	}
	if !strings.Contains(rendered, "<main") {
		t.Error("PageBase should include main")
	}
	if !strings.Contains(rendered, "<footer") {
		t.Error("PageBase should include footer")
	}
	if !strings.Contains(rendered, "Copyright") {
		t.Error("PageBase should include copyright")
	}
	if !strings.Contains(rendered, `href="/"`) {
		t.Error("PageBase should include home link")
	}
	if !strings.Contains(rendered, `href="/about"`) {
		t.Error("PageBase should include about link")
	}
}

func TestSvgIcon(t *testing.T) {
	tests := []struct {
		name string
		fn   func(int) elem.Node
	}{
		{"Instagram", Instagram},
		{"Linkedin", Linkedin},
		{"Github", Github},
		{"Discord", Discord},
		{"Twitter", Twitter},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			icon := tt.fn(24)
			rendered := icon.Render()

			if !strings.Contains(rendered, "<svg") {
				t.Errorf("%s should render an SVG element", tt.name)
			}
			if !strings.Contains(rendered, "<path") {
				t.Errorf("%s should contain a path element", tt.name)
			}
			if !strings.Contains(rendered, `height="24"`) {
				t.Errorf("%s should have height=24", tt.name)
			}
			if !strings.Contains(rendered, `width="24"`) {
				t.Errorf("%s should have width=24", tt.name)
			}
		})
	}
}

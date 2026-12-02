package html

import (
	"fmt"
	"html"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/chasefleming/elem-go"
	a "github.com/chasefleming/elem-go/attrs"

	"github.com/kradalby/kra/data"
	"github.com/kradalby/kra/seo"
)

const (
	siteName = "kradalby.no"
	SiteURL  = "https://kradalby.no"
)

// renderAttrs renders HTML attributes from a Props map with proper escaping.
func renderAttrs(props a.Props) string {
	var b strings.Builder

	// Keys are sorted so the rendered output is deterministic.
	for _, key := range slices.Sorted(maps.Keys(props)) {
		fmt.Fprintf(&b, ` %s="%s"`, key, html.EscapeString(props[key]))
	}

	return b.String()
}

// Custom SVG helper functions since elem-go doesn't provide them
func Svg(props a.Props, children ...elem.Node) elem.Node {
	attrs := renderAttrs(props)

	var childrenHTML strings.Builder
	for _, child := range children {
		if child != nil {
			childrenHTML.WriteString(child.Render())
		}
	}

	return elem.Raw(fmt.Sprintf(`<svg%s>%s</svg>`, attrs, childrenHTML.String()))
}

func Path(props a.Props) elem.Node {
	attrs := renderAttrs(props)

	return elem.Raw(fmt.Sprintf(`<path%s />`, attrs))
}

// SvgIcon creates a standard SVG icon with the given size and path data.
func SvgIcon(size int, pathData string) elem.Node {
	return Svg(
		a.Props{
			"height":  strconv.Itoa(size),
			"width":   strconv.Itoa(size),
			"viewBox": "0 0 24 24",
			"xmlns":   "http://www.w3.org/2000/svg",
			"x":       "0px",
		},
		Path(a.Props{"d": pathData}),
	)
}

func Alink(href, text string) *elem.Element {
	return elem.A(
		a.Props{a.Href: href},
		elem.Text(text),
	)
}

func LinkElem(href string, element elem.Node, extraProps ...a.Props) *elem.Element {
	props := a.Props{a.Href: href}
	for _, extra := range extraProps {
		maps.Copy(props, extra)
	}

	return elem.A(
		props,
		element,
	)
}

func Bootstrap(meta seo.Meta, props a.Props, children ...elem.Node) (*elem.Element, error) {
	tags, err := seo.Tags(SiteURL, meta)
	if err != nil {
		return nil, err
	}

	head := append([]elem.Node{
		elem.Meta(a.Props{
			a.Charset: "utf-8",
		}),
		elem.Meta(a.Props{
			a.Name:    "viewport",
			a.Content: "width=device-width, initial-scale=1",
		}),
		elem.Script(a.Props{
			a.Src:             "https://umami.kradalby.no/script.js",
			a.Async:           "true",
			"data-website-id": "a3ba0493-127b-4de7-a889-f029c9ef5726",
		}),
	}, tags...)

	return elem.Html(
		a.Props{
			a.Lang: "en",
		},
		elem.Head(nil, head...),
		elem.Body(
			props,
			children...,
		),
	), nil
}

func PageBase(meta seo.Meta, children ...elem.Node) (*elem.Element, error) {
	meta.SiteName = siteName
	main := append([]elem.Node{
		elem.Header(
			nil,
			elem.H1(nil, elem.Text(meta.FullTitle())),
		),
	}, children...)
	return Bootstrap(
		meta,
		nil,
		elem.Nav(
			nil,
			elem.A(
				a.Props{
					a.Href: "/",
				},
				elem.Text("home"),
			),
			elem.Text(" - "),
			// elem.A(
			// 	a.Props{
			// 		a.Href: "/posts",
			// 	},
			// 	elem.Text("posts"),
			// ),
			elem.A(
				a.Props{
					a.Href: "/about",
				},
				elem.Text("about me"),
			),
			elem.Text(" - "),
			elem.A(
				a.Props{
					a.Href: "https://resume.kradalby.no",
				},
				elem.Text("resume ↗"),
			),
		),
		elem.Main(
			nil,
			main...,
		),
		elem.Footer(
			nil,
			elem.P(
				nil,
				elem.Text(fmt.Sprintf("Copyright © %d - Kristoffer Dalby", time.Now().Year())),
			),
		),
	)
}

// Search engines read these as the site's owner and the site itself.
var (
	person = map[string]any{
		"@type":    "Person",
		"name":     "Kristoffer Dalby",
		"url":      SiteURL + "/",
		"jobTitle": "Software engineer",
		"worksFor": map[string]string{"@type": "Organization", "name": "Tailscale"},
		"sameAs": []string{
			"https://github.com/kradalby",
			"https://linkedin.com/in/kradalby",
			"https://instagram.com/kradalby",
			"https://twitter.com/kradalby",
		},
	}
	website = map[string]string{"@type": "WebSite", "name": siteName, "url": SiteURL + "/"}
)

func Home() (*elem.Element, error) {
	return PageBase(
		seo.Meta{
			Title:       "Kristoffer Dalby",
			Description: "Software engineer at Tailscale and maintainer of Headscale.",
			Path:        "/",
			JSONLD:      []any{person, website},
		},
		Gravatar(400),
		elem.P(
			nil,
			elem.Text("Software engineer at "),
			Alink("https://tailscale.com", "Tailscale"),
			elem.Text(" and maintainer of "),
			Alink("https://github.com/juanfont/headscale", "Headscale"),
		),
		elem.P(
			nil,
			elem.Text("Travelling, bouldering, cooking, photography."),
		),
		LinkElem("https://github.com/kradalby", Github(48), a.Props{"aria-label": "GitHub"}),
		LinkElem("https://linkedin.com/in/kradalby", Linkedin(48), a.Props{"aria-label": "LinkedIn"}),
		LinkElem("https://discordapp.com/users/134699346774982656", Discord(48), a.Props{"aria-label": "Discord"}),
		LinkElem("https://instagram.com/kradalby", Instagram(48), a.Props{"aria-label": "Instagram"}),
		LinkElem("https://twitter.com/kradalby", Twitter(48), a.Props{"aria-label": "Twitter"}),
	)
}

func About() (*elem.Element, error) {
	return PageBase(
		seo.Meta{
			Title:       "About me",
			Description: "About Kristoffer Dalby - software engineer, traveller, boulderer.",
			Path:        "/about",
		},
		elem.H3(nil, elem.Text("Hi, I am Kristoffer")),
		elem.P(
			nil,
			elem.Text(
				"I am Software engineer from Norway, currently living in Leiden, The Netherlands and slowly travelling the world.",
			),
		),
		elem.P(
			nil,
			elem.Text("I work as a Member of Technical Staff at "),
			Alink("https://tailscale.com", "Tailscale"),
			elem.Text(" where I work on both Tailscale and "),
			Alink("https://github.com/juanfont/headscale", "Headscale"),
			elem.Text(", an open source, self-hosted version of the Tailscale control server."),
		),
		elem.P(
			nil,
			elem.Text("I have a Master in Informatics from "),
			Alink("https://www.ntnu.edu", "Norwegian University of Science and Technology"),
			elem.Text(
				". After finishing my master, I moved abroad to participate in a two year Young Graduate Trainee program at the ",
			),
			Alink("https://esa.int", "European Space Agency"),
			elem.Text("."),
		),
		elem.P(
			nil,
			elem.Text(
				"Outside of work, I am a passionate traveller, amateur boulderer and sometimes I dabbles in photography and cooking.",
			),
		),
		Gravatar(400),
		elem.H2(nil, elem.Text("Public speaking")),
		elem.P(
			nil,
			elem.Text("I have done some public speaking, here is a list of publicly available talks:"),
		),
		elem.Ul(
			nil,
			elem.Li(
				nil,
				Alink(
					"https://fosdem.org/2026/schedule/event/KYQ3LL-headscale-the-complementary-open-source-clone/",
					"Headscale & Tailscale: The complementary open source clone [FOSDEM 2026, Brussels]",
				),
			),
			elem.Li(
				nil,
				Alink(
					"https://archive.fosdem.org/2024/schedule/event/fosdem-2024-3597-go-lightning-talks/",
					"Go Lightning Talks: I am never writing HTML again (@6:25) [FOSDEM 2024, Brussels]",
				),
			),
			elem.Li(
				nil,
				Alink(
					"https://www.youtube.com/watch?v=5KmT8k4wICQ",
					"Using Tailscale without using Tailscale [Cloud Native Rejekts 2023, Amsterdam]",
				),
			),
			elem.Li(
				nil,
				Alink(
					"https://fosdem.org/2023/schedule/event/goheadscale/",
					"Headscale: How we are using integration testing to reimplement Tailscale [FOSDEM 2023, Brussels]",
				),
			),
		),
	)
}

func Salary() (*elem.Element, error) {
	salaries, err := data.ReadSalaries()
	if err != nil {
		return nil, fmt.Errorf("failed to read salaries: %w", err)
	}

	return PageBase(
		seo.Meta{
			Title:       "Salary transparency",
			Description: "Kristoffer Dalby's salary history for pay transparency.",
			Path:        "/salary",
		},
		elem.P(nil, elem.Text("")),
		elem.P(
			nil,
			elem.Text(
				"Pay discrimination is a huge problem and different gaps are continuously growing larger. Publicly available data is one of the ways we can empower people to close these gaps by knowing their worth when they come to the negotiation table. People seem to often come to the table with an expectation, that is lower than their actually worth, based on things like lack of salary transparency, imposter syndrom and stigmatising talking and asking for salary.",
			),
		),
		elem.P(
			nil,
			elem.Text(
				"Companies will rarely and gladly offer a fair salary based on an employees worth based on their peers if they do not ask for it.",
			),
		),
		elem.H2(nil, elem.Text("Ethos")),
		elem.P(
			nil,
			elem.Text(
				"I believe that the only entity that benefits from hidden salaries are employers/companies. Not employees.",
			),
		),
		elem.H2(nil, elem.Text("Data")),
		elem.P(
			nil,
			elem.Text(
				"This data is compiled from contracts, payslips and memory, it might not be 100% accurate, but sufficient to show the general idea. These salaries are spread across multiple countries, currencies and different pay models (fixed/bonus/equity) and might not show an easy to compare picture.",
			),
		),
		elem.P(
			nil,
			elem.Text(
				"Company information has intentionally been omitted and if there were information that would have been sensitive, it has been removed.",
			),
		),

		elem.Table(
			nil,
			elem.Raw("<caption>Salary history</caption>"),
			elem.THead(
				nil,
				elem.Tr(
					nil,
					elem.Th(nil, elem.Text("Title")),
					elem.Th(nil, elem.Text("Start date")),
					elem.Th(nil, elem.Text("End date")),
					elem.Th(nil, elem.Text("How I left")),
					elem.Th(nil, elem.Text("Salary")),
					elem.Th(nil, elem.Text("Note")),
				),
			),
			elem.TBody(
				nil,
				SalaryRows(salaries)...,
			),
		),
		elem.P(nil, elem.Text("I aim to update this when typically change events happens like:")),
		elem.Ul(
			nil,
			elem.Li(nil, elem.Text("I leave a job")),
			elem.Li(nil, elem.Text("My title or level changes")),
			elem.Li(nil, elem.Text("I get a raise")),
			elem.Li(nil, elem.Text("I am let go")),
		),
		elem.H2(nil, elem.Text("Contributing")),
		elem.P(
			nil,
			elem.Text(
				"The best way to help out is to join in and publish your salary information, that way more people get more knowledge and we can remove even more of the stigma related to salaries and make sure people are treated fairly.",
			),
		),
	)
}

func SalaryRows(items data.Salaries) []elem.Node {
	return elem.TransformEach(items, func(sal data.Salary) elem.Node {
		return elem.Tr(
			nil,
			elem.Td(nil, elem.Text(sal.Title)),
			elem.Td(nil, elem.Text(sal.StartDate)),
			elem.Td(nil, elem.Text(sal.EndDate)),
			elem.Td(nil, elem.Text(sal.HowILeft)),
			elem.Td(nil, elem.Text(sal.Salary)),
			elem.Td(nil, elem.Text(sal.Note)),
		)
	})
}

func Gravatar(size int) *elem.Element {
	url := fmt.Sprintf(
		"https://gravatar.com/avatar/e77f306a388b9463ad2310c8f041d42a?s=%d&d=robohash&r=x",
		size,
	)

	return elem.Img(
		a.Props{
			a.Src: url,
			a.Alt: "Photo of Kristoffer Dalby",
		},
	)
}

const githubPath = "M 12 2 C 6.476563 2 2 6.476563 2 12 C 2 17.523438 6.476563 22 12 22 C 17.523438 22 22 17.523438 22 12 C 22 6.476563 17.523438 2 12 2 Z M 12 4 C 16.410156 4 20 7.589844 20 12 C 20 12.46875 19.953125 12.929688 19.875 13.375 C 19.628906 13.320313 19.265625 13.253906 18.84375 13.25 C 18.53125 13.246094 18.140625 13.296875 17.8125 13.34375 C 17.925781 12.996094 18 12.613281 18 12.21875 C 18 11.257813 17.53125 10.363281 16.78125 9.625 C 16.988281 8.855469 17.191406 7.535156 16.65625 7 C 15.074219 7 14.199219 8.128906 14.15625 8.1875 C 13.667969 8.070313 13.164063 8 12.625 8 C 11.933594 8 11.273438 8.125 10.65625 8.3125 L 10.84375 8.15625 C 10.84375 8.15625 9.964844 6.9375 8.34375 6.9375 C 7.777344 7.507813 8.035156 8.953125 8.25 9.6875 C 7.484375 10.417969 7 11.28125 7 12.21875 C 7 12.546875 7.078125 12.859375 7.15625 13.15625 C 6.878906 13.125 5.878906 13.03125 5.46875 13.03125 C 5.105469 13.03125 4.542969 13.117188 4.09375 13.21875 C 4.03125 12.820313 4 12.414063 4 12 C 4 7.589844 7.589844 4 12 4 Z M 5.46875 13.28125 C 5.863281 13.28125 7.0625 13.421875 7.21875 13.4375 C 7.238281 13.492188 7.257813 13.542969 7.28125 13.59375 C 6.851563 13.554688 6.019531 13.496094 5.46875 13.5625 C 5.101563 13.605469 4.632813 13.738281 4.21875 13.84375 C 4.1875 13.71875 4.148438 13.597656 4.125 13.46875 C 4.5625 13.375 5.136719 13.28125 5.46875 13.28125 Z M 18.84375 13.5 C 19.242188 13.503906 19.605469 13.570313 19.84375 13.625 C 19.832031 13.691406 19.796875 13.746094 19.78125 13.8125 C 19.527344 13.753906 19.109375 13.667969 18.625 13.65625 C 18.390625 13.652344 18.015625 13.664063 17.6875 13.6875 C 17.703125 13.65625 17.707031 13.625 17.71875 13.59375 C 18.058594 13.546875 18.492188 13.496094 18.84375 13.5 Z M 6.09375 13.78125 C 6.65625 13.785156 7.183594 13.824219 7.40625 13.84375 C 7.929688 14.820313 8.988281 15.542969 10.625 15.84375 C 10.222656 16.066406 9.863281 16.378906 9.59375 16.75 C 9.359375 16.769531 9.113281 16.78125 8.875 16.78125 C 8.179688 16.78125 7.746094 16.160156 7.375 15.625 C 7 15.089844 6.539063 15.03125 6.28125 15 C 6.019531 14.96875 5.929688 15.117188 6.0625 15.21875 C 6.824219 15.804688 7.097656 16.5 7.40625 17.125 C 7.683594 17.6875 8.265625 18 8.90625 18 L 9.03125 18 C 9.011719 18.109375 9 18.210938 9 18.3125 L 9 19.40625 C 6.691406 18.472656 4.933594 16.5 4.28125 14.0625 C 4.691406 13.960938 5.152344 13.855469 5.5 13.8125 C 5.660156 13.792969 5.863281 13.777344 6.09375 13.78125 Z M 18.625 13.90625 C 19.074219 13.917969 19.472656 14.003906 19.71875 14.0625 C 19.167969 16.132813 17.808594 17.855469 16 18.90625 L 16 18.3125 C 16 17.460938 15.328125 16.367188 14.375 15.84375 C 15.957031 15.554688 16.988281 14.863281 17.53125 13.9375 C 17.910156 13.910156 18.355469 13.898438 18.625 13.90625 Z M 12.5 18 C 12.773438 18 13 18.226563 13 18.5 L 13 19.9375 C 12.671875 19.980469 12.339844 20 12 20 L 12 18.5 C 12 18.226563 12.226563 18 12.5 18 Z M 10.5 19 C 10.773438 19 11 19.226563 11 19.5 L 11 19.9375 C 10.664063 19.894531 10.324219 19.832031 10 19.75 L 10 19.5 C 10 19.226563 10.226563 19 10.5 19 Z M 14.5 19 C 14.742188 19 14.953125 19.175781 15 19.40625 C 14.675781 19.539063 14.34375 19.660156 14 19.75 L 14 19.5 C 14 19.226563 14.226563 19 14.5 19 Z"

func Instagram(size int) elem.Node {
	return SvgIcon(size, "M 8 3 C 5.239 3 3 5.239 3 8 L 3 16 C 3 18.761 5.239 21 8 21 L 16 21 C 18.761 21 21 18.761 21 16 L 21 8 C 21 5.239 18.761 3 16 3 L 8 3 z M 18 5 C 18.552 5 19 5.448 19 6 C 19 6.552 18.552 7 18 7 C 17.448 7 17 6.552 17 6 C 17 5.448 17.448 5 18 5 z M 12 7 C 14.761 7 17 9.239 17 12 C 17 14.761 14.761 17 12 17 C 9.239 17 7 14.761 7 12 C 7 9.239 9.239 7 12 7 z M 12 9 A 3 3 0 0 0 9 12 A 3 3 0 0 0 12 15 A 3 3 0 0 0 15 12 A 3 3 0 0 0 12 9 z")
}

func Linkedin(size int) elem.Node {
	return SvgIcon(size, "M19,3H5C3.895,3,3,3.895,3,5v14c0,1.105,0.895,2,2,2h14c1.105,0,2-0.895,2-2V5C21,3.895,20.105,3,19,3z M9,17H6.477v-7H9 V17z M7.694,8.717c-0.771,0-1.286-0.514-1.286-1.2s0.514-1.2,1.371-1.2c0.771,0,1.286,0.514,1.286,1.2S8.551,8.717,7.694,8.717z M18,17h-2.442v-3.826c0-1.058-0.651-1.302-0.895-1.302s-1.058,0.163-1.058,1.302c0,0.163,0,3.826,0,3.826h-2.523v-7h2.523v0.977 C13.93,10.407,14.581,10,15.802,10C17.023,10,18,10.977,18,13.174V17z")
}

func Github(size int) elem.Node {
	return SvgIcon(size, githubPath)
}

func Discord(size int) elem.Node {
	return SvgIcon(size, "M19.952,5.672c-1.904-1.531-4.916-1.79-5.044-1.801c-0.201-0.017-0.392,0.097-0.474,0.281 c-0.006,0.012-0.072,0.163-0.145,0.398c1.259,0.212,2.806,0.64,4.206,1.509c0.224,0.139,0.293,0.434,0.154,0.659 c-0.09,0.146-0.247,0.226-0.407,0.226c-0.086,0-0.173-0.023-0.252-0.072C15.584,5.38,12.578,5.305,12,5.305S8.415,5.38,6.011,6.872 c-0.225,0.14-0.519,0.07-0.659-0.154c-0.14-0.225-0.07-0.519,0.154-0.659c1.4-0.868,2.946-1.297,4.206-1.509 c-0.074-0.236-0.14-0.386-0.145-0.398C9.484,3.968,9.294,3.852,9.092,3.872c-0.127,0.01-3.139,0.269-5.069,1.822 C3.015,6.625,1,12.073,1,16.783c0,0.083,0.022,0.165,0.063,0.237c1.391,2.443,5.185,3.083,6.05,3.111c0.005,0,0.01,0,0.015,0 c0.153,0,0.297-0.073,0.387-0.197l0.875-1.202c-2.359-0.61-3.564-1.645-3.634-1.706c-0.198-0.175-0.217-0.477-0.042-0.675 c0.175-0.198,0.476-0.217,0.674-0.043c0.029,0.026,2.248,1.909,6.612,1.909c4.372,0,6.591-1.891,6.613-1.91 c0.198-0.172,0.5-0.154,0.674,0.045c0.174,0.198,0.155,0.499-0.042,0.673c-0.07,0.062-1.275,1.096-3.634,1.706l0.875,1.202 c0.09,0.124,0.234,0.197,0.387,0.197c0.005,0,0.01,0,0.015,0c0.865-0.027,4.659-0.667,6.05-3.111 C22.978,16.947,23,16.866,23,16.783C23,12.073,20.985,6.625,19.952,5.672z M8.891,14.87c-0.924,0-1.674-0.857-1.674-1.913 s0.749-1.913,1.674-1.913s1.674,0.857,1.674,1.913S9.816,14.87,8.891,14.87z M15.109,14.87c-0.924,0-1.674-0.857-1.674-1.913 s0.749-1.913,1.674-1.913c0.924,0,1.674,0.857,1.674,1.913S16.033,14.87,15.109,14.87z")
}

func Twitter(size int) elem.Node {
	return SvgIcon(size, "M22,3.999c-0.78,0.463-2.345,1.094-3.265,1.276c-0.027,0.007-0.049,0.016-0.075,0.023c-0.813-0.802-1.927-1.299-3.16-1.299 c-2.485,0-4.5,2.015-4.5,4.5c0,0.131-0.011,0.372,0,0.5c-3.353,0-5.905-1.756-7.735-4c-0.199,0.5-0.286,1.29-0.286,2.032 c0,1.401,1.095,2.777,2.8,3.63c-0.314,0.081-0.66,0.139-1.02,0.139c-0.581,0-1.196-0.153-1.759-0.617c0,0.017,0,0.033,0,0.051 c0,1.958,2.078,3.291,3.926,3.662c-0.375,0.221-1.131,0.243-1.5,0.243c-0.26,0-1.18-0.119-1.426-0.165 c0.514,1.605,2.368,2.507,4.135,2.539c-1.382,1.084-2.341,1.486-5.171,1.486H2C3.788,19.145,6.065,20,8.347,20 C15.777,20,20,14.337,20,8.999c0-0.086-0.002-0.266-0.005-0.447C19.995,8.534,20,8.517,20,8.499c0-0.027-0.008-0.053-0.008-0.08 c-0.003-0.136-0.006-0.263-0.009-0.329c0.79-0.57,1.475-1.281,2.017-2.091c-0.725,0.322-1.503,0.538-2.32,0.636 C20.514,6.135,21.699,4.943,22,3.999z")
}

// NotFound has no Path, so no canonical link, and stays out of the index.
func NotFound() (*elem.Element, error) {
	return PageBase(
		seo.Meta{Title: "Not found", NoIndex: true},
		elem.P(nil, elem.Text("This page does not exist. "), Alink("/", "Go home"), elem.Text(".")),
	)
}

// LLMs is /llms.txt; pages are the sitemap's, so both name the same pages.
func LLMs(pages []seo.Page) string {
	return seo.LLMs(SiteURL, seo.Site{
		Name:    "Kristoffer Dalby",
		Summary: "Personal site of Kristoffer Dalby, software engineer at Tailscale and maintainer of Headscale, an open source, self-hosted implementation of the Tailscale control server.",
		Facts: []string{
			"From Norway, lives in Leiden, The Netherlands",
			"Member of Technical Staff at Tailscale",
			"Master in Informatics from the Norwegian University of Science and Technology (NTNU)",
			"Former Young Graduate Trainee at the European Space Agency",
		},
		Sections: []seo.Section{
			{Title: "Pages", Items: seo.PageItems(pages)},
			{Title: "Elsewhere", Items: []seo.Item{
				{Text: "GitHub", Path: "https://github.com/kradalby"},
				{Text: "Headscale", Path: "https://github.com/juanfont/headscale"},
				{Text: "LinkedIn", Path: "https://linkedin.com/in/kradalby"},
				{Text: "Resume", Path: "https://resume.kradalby.no"},
			}},
		},
	})
}

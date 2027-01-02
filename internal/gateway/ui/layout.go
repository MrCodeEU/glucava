package ui

import (
	"net/http"

	g "maragu.dev/gomponents"
	. "maragu.dev/gomponents/html"
)

// The look is Glucava's: the same design tokens (static/input.css imports its
// stylesheet) and the same data-component convention. Class strings must be
// whole literals for the Tailwind scanner; run "make gateway-css" after
// changing them.
var compClasses = map[string]string{
	"card":      "mb-4 rounded-card border border-line bg-surface p-4 shadow-card last:mb-0 sm:p-5",
	"grid":      "mb-4 grid grid-cols-[repeat(auto-fit,minmax(min(9.5rem,100%),1fr))] gap-4 [&>*]:mb-0",
	"pagehead":  "mb-5 flex flex-wrap items-start justify-between gap-3 [&_p]:mb-0",
	"actions":   "flex flex-wrap items-center gap-2",
	"tablewrap": "overflow-auto",
	"table":     "w-full border-collapse text-sm",
	"empty":     "rounded-lg border border-dashed border-line px-4 py-10 text-center text-ink-2",
	"field":     "mb-3.5",
	"secretbox": "my-3 rounded-lg border border-dashed border-accent bg-surface-2 p-3",
	"loginwrap": "grid min-h-screen place-items-center p-4 [&_[data-component=card]]:w-full [&_[data-component=card]]:max-w-sm",
	"button": "inline-flex cursor-pointer items-center justify-center gap-1.5 rounded-lg border border-line bg-surface px-3.5 py-2 " +
		"text-sm font-semibold leading-tight text-ink no-underline shadow-xs transition hover:no-underline not-data-[variant]:hover:bg-surface-2 " +
		"data-[variant=primary]:border-accent data-[variant=primary]:bg-accent data-[variant=primary]:text-accent-ink data-[variant=primary]:hover:brightness-110 " +
		"data-[variant=danger]:text-bad data-[variant=danger]:hover:bg-bad/10",
	"badge": "inline-flex items-center gap-1 whitespace-nowrap rounded-full border border-line bg-surface-2 px-2 py-0.5 text-xs font-semibold text-ink-2 " +
		"data-[variant=ok]:border-ok/35 data-[variant=ok]:bg-ok/10 data-[variant=ok]:text-ok " +
		"data-[variant=error]:border-bad/35 data-[variant=error]:bg-bad/10 data-[variant=error]:text-bad " +
		"data-[variant=warning]:border-warn/35 data-[variant=warning]:bg-warn/10 data-[variant=warning]:text-warn",
	"notice": "mb-3 rounded-lg border border-l-4 border-line border-l-info bg-surface-2 px-3.5 py-2.5 text-sm " +
		"data-[variant=error]:border-l-bad data-[variant=warning]:border-l-warn data-[variant=ok]:border-l-ok",
}

const navClass = "whitespace-nowrap rounded-lg px-3 py-2 text-sm font-medium text-ink-2 no-underline hover:bg-surface-2 hover:text-ink hover:no-underline " +
	"aria-[current]:bg-surface-2 aria-[current]:text-ink"

func comp(name string, extra ...g.Node) []g.Node {
	n := []g.Node{g.Attr("data-component", name)}
	if c := compClasses[name]; c != "" {
		n = append(n, Class(c))
	}
	return append(n, extra...)
}

func card(children ...g.Node) g.Node { return Div(append(comp("card"), children...)...) }

func grid(children ...g.Node) g.Node { return Div(append(comp("grid"), children...)...) }

func tile(label, value, sub string) g.Node {
	return Div(append(comp("card", g.Attr("data-tile", "")),
		Div(Class("label"), g.Text(label)), Div(Class("value"), g.Text(value)),
		g.If(sub != "", Div(Class("sub"), g.Text(sub))))...)
}

func button(variant, label string, attrs ...g.Node) g.Node {
	n := comp("button", g.If(variant != "", g.Attr("data-variant", variant)))
	n = append(n, attrs...)
	return Button(append(n, g.Text(label))...)
}

// post is a button that submits to action on its own.
func post(action, variant, label string) g.Node {
	return Form(Method("post"), Action(action), button(variant, label, Type("submit")))
}

func badge(variant, label string) g.Node {
	return Span(append(comp("badge", g.If(variant != "", g.Attr("data-variant", variant))), g.Text(label))...)
}

func notice(variant string, children ...g.Node) g.Node {
	return Div(append(append(comp("notice", g.Attr("data-variant", variant)), g.Attr("role", "status")), children...)...)
}

func noticeFor(code string) g.Node {
	n, ok := notices[code]
	if !ok {
		return nil
	}
	return notice(n.variant, g.Text(n.text))
}

func table(head []string, rows []g.Node) g.Node {
	cells := make([]g.Node, len(head))
	for i, h := range head {
		cells[i] = Th(g.Text(h))
	}
	return Div(append(comp("tablewrap"), Table(append(comp("table"), THead(Tr(cells...)), TBody(rows...))...))...)
}

func field(id, label, help string, input g.Node) g.Node {
	return Div(append(comp("field"),
		Label(For(id), Class("mb-1 block text-sm font-semibold"), g.Text(label)), input,
		g.If(help != "", Div(Class("help"), g.Text(help))))...)
}

func pageHead(title, sub string, actions ...g.Node) g.Node {
	return Div(append(comp("pagehead"),
		Div(H1(g.Text(title)), g.If(sub != "", P(Class("muted"), g.Text(sub)))),
		g.If(len(actions) > 0, Div(append(comp("actions"), actions...)...)))...)
}

const sourceURL = "https://github.com/MrCodeEU/glucava"

func (s *server) document(title string, body ...g.Node) g.Node {
	v := "?v=" + s.Build
	return g.Group([]g.Node{
		g.Raw("<!doctype html>"),
		HTML(Lang("en"),
			Head(
				Meta(Charset("utf-8")),
				Meta(Name("viewport"), Content("width=device-width, initial-scale=1")),
				Meta(Name("robots"), Content("noindex")),
				TitleEl(g.Text(title+" · strava-gateway")),
				Link(Rel("icon"), Type("image/svg+xml"), Href("/static/favicon.svg")),
				Link(Rel("stylesheet"), Href("/static/app.css"+v)),
				Script(Src("/static/ui.js"+v)),
			),
			Body(g.Group(body)),
		),
	})
}

// The AGPL requires offering the source to everyone who uses this over a network.
func footer() g.Node {
	return Div(Class("px-4 pb-24 pt-6 text-center text-xs text-ink-2"),
		g.Text("strava-gateway is an independent project, not affiliated with Strava. "),
		A(Href(sourceURL), Rel("noopener"), g.Text("Source (AGPL-3.0)")))
}

type navItem struct{ path, label string }

var (
	// Four entries, a bottom bar on phones. System leads to the pages below it.
	navItems    = []navItem{{"/", "Latest"}, {"/activities", "Activities"}, {"/log", "Log"}, {systemPath, "System"}}
	systemItems = []navItem{{systemPath, "Strava"}, {"/tokens", "Tokens"}, {"/api", "API"}, {"/settings", "Settings"}}
)

const systemPath = "/strava"

// page wraps body in the shell with navigation; active is the nav path.
func (s *server) page(title, active, noticeCode string, body ...g.Node) g.Node {
	inSystem := false
	var sub []g.Node
	for _, it := range systemItems {
		inSystem = inSystem || it.path == active
		sub = append(sub, A(Href(it.path), Class(navClass), g.Text(it.label), g.If(it.path == active, g.Attr("aria-current", "page"))))
	}
	links := make([]g.Node, len(navItems))
	for i, it := range navItems {
		current := ""
		switch {
		case it.path == systemPath && inSystem:
			current = "true"
		case it.path == active:
			current = "page"
		}
		links[i] = A(Href(it.path), Class(navClass+" text-center font-display text-base"), g.Text(it.label),
			g.If(current != "", g.Attr("aria-current", current)))
	}
	return s.document(title,
		Nav(g.Attr("data-component", "nav"), Class("sticky top-0 z-30 border-b border-line"),
			Div(Class("mx-auto flex h-14 max-w-5xl items-center gap-3 px-4"),
				A(Href("/"), Class("font-display text-xl font-extrabold text-ink no-underline hover:no-underline"), g.Text("strava-gateway")),
				Div(Class("flex gap-1 max-md:fixed max-md:inset-x-0 max-md:bottom-0 max-md:z-30 max-md:grid max-md:grid-cols-4 max-md:border-t max-md:border-line max-md:bg-night max-md:p-1 max-md:pb-[env(safe-area-inset-bottom)]"),
					g.Attr("aria-label", "Main"), g.Group(links)),
				Span(Class("flex-1")),
				button("", "Theme", Type("button"), g.Attr("data-theme-toggle", "")),
				post("/logout", "", "Sign out"),
			)),
		Main(Class("mx-auto w-full max-w-5xl px-4 pt-6"),
			g.If(inSystem, Div(Class("mb-4 flex flex-wrap gap-1"), g.Attr("aria-label", "System"), g.Group(sub))),
			noticeFor(noticeCode), g.Group(body)),
		footer(),
	)
}

func (s *server) lone(title, noticeCode string, body ...g.Node) g.Node {
	return s.document(title, Div(append(comp("loginwrap"),
		card(append([]g.Node{H1(g.Text("strava-gateway")), noticeFor(noticeCode)}, body...)...))...), footer())
}

func passwordInput(id, autocomplete string) g.Node {
	return Input(ID(id), Name(id), Type("password"), Required(), AutoComplete(autocomplete))
}

func (s *server) setupView(n string) g.Node {
	return s.lone("Setup", n,
		P(Class("muted"), g.Text("Choose the password for this gateway. The setup code is in the file setup-code in the data directory.")),
		Form(Method("post"), Action("/setup"),
			field("code", "Setup code", "", Input(ID("code"), Name("code"), Required(), AutoComplete("off"), AutoFocus())),
			field("password", "New password", "At least 12 characters.", passwordInput("password", "new-password")),
			button("primary", "Set password", Type("submit"))))
}

func (s *server) loginView(n string) g.Node {
	return s.lone("Sign in", n,
		Form(Method("post"), Action("/login"),
			field("password", "Password", "", passwordInput("password", "current-password")),
			button("primary", "Sign in", Type("submit"))))
}

func render(w http.ResponseWriter, code int, n g.Node) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(code)
	_ = n.Render(w)
}

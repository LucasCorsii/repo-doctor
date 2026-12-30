package qa

import (
	"testing"

	"github.com/LucasCorsii/repo-doctor/internal/audit"
)

// ---- README: link http(s) ----

// Promessa (README, "Detalhes que a tabela esconde"): "<img> não conta como link de demo" —
// HTML não diferencia maiúsculas de minúsculas.
func TestReadmeLinkIgnoresUppercaseImgTag(t *testing.T) {
	res := audit.Run(withReadme(`<IMG SRC="https://img.shields.io/badge/build-passing-brightgreen"/>`))
	if c := checkByID(t, res.Checks, "readme_link"); c.Points != 0 {
		t.Errorf("<IMG SRC=shields> contou como link de demo: %d/5, detail %q; queria 0/5 — um README só com badges não ganha ponto", c.Points, c.Detail)
	}
}

// Promessa (README): "imagens de markdown (![...](...)) não contam" — colchetes balanceados no alt
// são sintaxe de imagem válida no CommonMark.
func TestReadmeLinkIgnoresImageWithBracketsInAlt(t *testing.T) {
	res := audit.Run(withReadme(`![um[alt]com colchetes](https://x.com/a.png)`))
	if c := checkByID(t, res.Checks, "readme_link"); c.Points != 0 {
		t.Errorf("imagem com colchetes no alt contou como link: %d/5, detail %q; queria 0/5", c.Points, c.Detail)
	}
}

// Promessa (README): "contém link http(s)" em qualquer sintaxe — defesa contra falsos negativos.
func TestReadmeLinkCountsLinksInOddSyntaxes(t *testing.T) {
	cases := []struct{ name, content string }{
		{"autolink em <>", "<https://x.dev>"},
		{"markdown com título", `[demo](https://x.dev "Demo")`},
		{"HTML <a>", `<a href="https://x.dev">demo</a>`},
		{"parênteses na URL", "https://en.wikipedia.org/wiki/Foo_(bar)"},
		{"ponto e parêntese depois", "Veja https://x.dev/docs.)"},
		{"badge (imagem) com link por fora", "[![badge](https://img.shields.io/x)](https://x.dev)"},
	}
	for _, tc := range cases {
		if c := checkByID(t, audit.Run(withReadme(tc.content)).Checks, "readme_link"); c.Points != 5 {
			t.Errorf("%s: link real não contou: %d/5, detail %q", tc.name, c.Points, c.Detail)
		}
	}
}

// Fragilidade (CommonMark, invocado pelo próprio critério): títulos ATX aceitam até 3 espaços de
// indentação — "## " com indentação é seção.
func TestH2CountsIndentedHeadings(t *testing.T) {
	res := audit.Run(withReadme("   ## Instalação\n   ## Uso\n   ## Decisões\n"))
	if c := checkByID(t, res.Checks, "readme_sections"); c.Points != 5 {
		t.Errorf("três títulos ## com 3 espaços de indentação (válido no CommonMark) não contaram: %d/5, detail %q; queria 5/5", c.Points, c.Detail)
	}
}

// ---- Deploy/demo ----

// Promessa (README): "link no README para vercel.app, … (e subdomínios)" — só o HOST decide; nada em
// userinfo, query, fragmento ou path conta, e o parser de URL não pode ser enganado.
func TestDeployLinkRejectsHostSpoofing(t *testing.T) {
	cases := []struct{ name, content string }{
		{"barra invertida no host", `https://evil.com\.vercel.app/`},
		{"%2F no host", `https://evil.com%2F.vercel.app/`},
		{"userinfo disfarçando o host", `https://demo.vercel.app@evil.com/`},
		{"host de deploy só no query", `https://evil.com/?next=https://demo.vercel.app/`},
		{"host de deploy só no fragmento", `https://evil.com#https://demo.vercel.app`},
		{"domínio de deploy só no path", `https://evil.com/x.vercel.app/`},
		{"sem esquema não é link", `Demo em demo.vercel.app`},
		{"ftp não é http(s)", `ftp://demo.vercel.app/`},
		{"porta não numérica", `https://demo.vercel.app:abc/`},
	}
	for _, tc := range cases {
		if c := checkByID(t, audit.Run(withReadme(tc.content)).Checks, "deploy"); c.Points != 0 {
			t.Errorf("%s: %q valeu %d/15 (detail %q); queria 0/15", tc.name, tc.content, c.Points, c.Detail)
		}
	}
}

// Promessa (README): qualquer link http(s) cujo host seja domínio de deploy vale — defesa.
func TestDeployLinkAcceptsRealDeployLinks(t *testing.T) {
	cases := []struct{ name, content string }{
		{"github.io", "https://lucas.github.io/"},
		{"subdomínio de railway", "https://x.up.railway.app/a"},
		{"maiúsculas no host", "https://Demo.Vercel.APP/"},
		{"com porta", "https://demo.vercel.app:8443/"},
		{"ponto final", "Veja https://api.onrender.com/docs."},
		{"autolink em <>", "<https://x.netlify.app>"},
		{"markdown com título", `[demo](https://proj.netlify.app/ "Demo")`},
	}
	for _, tc := range cases {
		if c := checkByID(t, audit.Run(withReadme(tc.content)).Checks, "deploy"); c.Points != 15 {
			t.Errorf("%s: link de deploy real não contou: %d/15, detail %q", tc.name, c.Points, c.Detail)
		}
	}
}

// Promessa (README): "homepage preenchida OU link no README" — a homepage basta, mesmo sem README lido.
func TestHomepageWinsWhenReadmeUnreadable(t *testing.T) {
	ev := perfectEvidence()
	ev.Repo.Homepage = "https://qualquer.site"
	ev.Readme, ev.ReadmeErr = nil, errBoom
	if c := checkByID(t, audit.Run(ev).Checks, "deploy"); c.Points != 15 || !c.Audited {
		t.Errorf("homepage deveria valer 15 auditado sem o README, veio %+v", c)
	}
}

// Promessa (README): "campo homepage preenchido" — só espaços não é preenchido; o README decide.
func TestHomepageOnlySpacesIsNotFilled(t *testing.T) {
	ev := withReadme("sem link algum")
	ev.Repo.Homepage = "   "
	if c := checkByID(t, audit.Run(ev).Checks, "deploy"); c.Points != 0 || !c.Audited {
		t.Errorf("homepage só com espaços valeu pontos: %+v; queria 0/15 auditado", c)
	}
}

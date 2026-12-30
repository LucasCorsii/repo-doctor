// Command repo-doctor diagnostica a saúde de um repositório GitHub com um score de 0 a 100.
//
// repo-doctor check <owner/repo> [--json]        auditoria, score e maiores ganhos
// repo-doctor badge <owner/repo> [--out a.svg]   SVG do score, estilo shields
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"regexp"
	"strings"

	"github.com/LucasCorsii/repo-doctor/internal/audit"
	"github.com/LucasCorsii/repo-doctor/internal/config"
	"github.com/LucasCorsii/repo-doctor/internal/github"
	"github.com/LucasCorsii/repo-doctor/internal/render"
)

// badgeLabel é o texto à esquerda do badge SVG.
const badgeLabel = "repo-doctor"

const usageText = `repo-doctor — diagnostica a saúde de um repositório GitHub com um score de 0 a 100

Uso:
  repo-doctor check <owner/repo> [--json]        auditoria completa: score, critérios e maiores ganhos
  repo-doctor badge <owner/repo> [--out a.svg]   SVG estilo shields com o score (sem --out, imprime no stdout)
  repo-doctor --help                             mostra esta mensagem

<owner/repo> também aceita a URL do GitHub (https://github.com/owner/repo).

Variáveis de ambiente:
  GITHUB_TOKEN   opcional — sem token 60 req/h, com token 5.000/h
  NO_COLOR       se definida e não vazia, desliga as cores (pipe/arquivo nunca recebem cor)
`

// Collector é a fronteira de I/O de main. Os testes injetam um cliente apontado para um
// httptest — ou um fake — e o resto do programa não sabe que existe rede.
type Collector interface {
	Collect(ctx context.Context, owner, repo string) (audit.Evidence, error)
}

// Options são as dependências de run.
type Options struct {
	Collector Collector
	Color     bool
}

func main() {
	env := config.FromEnv()
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr, Options{
		Collector: github.New(github.Config{Token: env.Token}),
		Color:     !env.NoColor && render.IsTerminal(os.Stdout),
	}))
}

// run executa um comando e devolve o exit code: 0 ok, 1 erro de uso ou de execução.
func run(args []string, stdout, stderr io.Writer, opts Options) int {
	if len(args) == 0 {
		return usageError(stderr, "nenhum comando informado")
	}
	cmd := args[0]
	switch cmd {
	case "-h", "--help", "help":
		fmt.Fprint(stdout, usageText)
		return 0
	case "check", "badge":
	default:
		return usageError(stderr, "comando desconhecido: "+cmd)
	}

	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	fs.SetOutput(io.Discard) // as mensagens de erro são nossas
	fs.Usage = func() {}
	var jsonOut bool
	var out string
	switch cmd {
	case "check":
		fs.BoolVar(&jsonOut, "json", false, "saída em JSON")
	case "badge":
		fs.StringVar(&out, "out", "", "caminho do arquivo SVG")
	}

	// O pacote flag para no primeiro posicional. Retomamos o parsing a cada um para
	// aceitar a forma `check owner/repo --json` (flag depois do argumento).
	var positional []string
	rest := args[1:]
	for {
		err := fs.Parse(rest)
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprint(stdout, usageText)
			return 0
		}
		if err != nil {
			return usageError(stderr, err.Error())
		}
		if fs.NArg() == 0 {
			break
		}
		positional = append(positional, fs.Arg(0))
		rest = fs.Args()[1:]
	}
	if len(positional) != 1 {
		return usageError(stderr, "esperado exatamente 1 argumento <owner/repo>")
	}
	ref, err := parseRef(positional[0])
	if err != nil {
		return usageError(stderr, err.Error())
	}

	ev, err := opts.Collector.Collect(context.Background(), ref.Owner, ref.Name)
	if err != nil {
		fmt.Fprintf(stderr, "erro: %v\n", err)
		return 1
	}
	res := audit.Run(ev)

	if cmd == "badge" {
		return writeBadge(stdout, stderr, res, out)
	}
	if jsonOut {
		return writeJSON(stdout, stderr, res)
	}
	if err := render.NewTerminal(stdout, opts.Color).Report(res); err != nil {
		fmt.Fprintf(stderr, "erro: %v\n", err)
		return 1
	}
	return 0
}

// ref é um repositório qualificado.
type ref struct{ Owner, Name string }

var (
	nameRe        = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
	errInvalidRef = errors.New("formato esperado: owner/repo (ex.: LucasCorsii/repo-doctor)")
)

// parseRef aceita "owner/repo" ou a URL do GitHub, com ou sem ".git".
func parseRef(s string) (ref, error) {
	s = strings.TrimSpace(s)
	var path string
	switch {
	case strings.Contains(s, "://"):
		u, err := url.Parse(s)
		if err != nil || !(strings.EqualFold(u.Hostname(), "github.com") || strings.EqualFold(u.Hostname(), "www.github.com")) {
			return ref{}, errors.New("só repositórios do github.com são suportados")
		}
		path = u.Path
	case strings.HasPrefix(strings.ToLower(s), "github.com/"):
		path = s[len("github.com/"):]
	default:
		path = s
	}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return ref{}, errInvalidRef
	}
	owner, name := parts[0], strings.TrimSuffix(parts[1], ".git")
	if !nameRe.MatchString(owner) || !nameRe.MatchString(name) ||
		owner == "." || owner == ".." || name == "." || name == ".." {
		return ref{}, errInvalidRef
	}
	return ref{Owner: owner, Name: name}, nil
}

func writeJSON(stdout, stderr io.Writer, res audit.Result) int {
	data, err := json.MarshalIndent(res, "", "  ")
	if err == nil {
		_, err = fmt.Fprintln(stdout, string(data))
	}
	if err != nil {
		fmt.Fprintf(stderr, "erro: %v\n", err)
		return 1
	}
	return 0
}

func writeBadge(stdout, stderr io.Writer, res audit.Result, out string) int {
	svg, err := render.Badge(badgeLabel, res.Score)
	if err == nil && out != "" {
		err = os.WriteFile(out, []byte(svg), 0o644)
	}
	if err != nil {
		fmt.Fprintf(stderr, "erro: %v\n", err)
		return 1
	}
	// Score com critério não auditado vem subestimado — o aviso vai no stderr, nunca no SVG.
	// Também passa por Clean: o aviso embute caminhos que vêm da árvore do repositório.
	for _, w := range res.Warnings {
		fmt.Fprintf(stderr, "aviso: %s\n", render.Clean(w))
	}
	if out == "" {
		if _, err := fmt.Fprint(stdout, svg); err != nil {
			fmt.Fprintf(stderr, "erro: %v\n", err)
			return 1
		}
		return 0
	}
	fmt.Fprintf(stderr, "badge salvo em %s (%d/100)\n", out, res.Score)
	return 0
}

func usageError(stderr io.Writer, msg string) int {
	fmt.Fprintf(stderr, "erro: %s\nRun \"repo-doctor --help\" para ver o uso.\n", msg)
	return 1
}

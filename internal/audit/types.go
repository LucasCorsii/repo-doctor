// Package audit contém a lógica pura do diagnóstico: critérios, soma ponderada e
// ordenação dos ganhos. Nada aqui faz I/O — a evidência chega pronta do pacote github
// e a mesma evidência produz sempre o mesmo resultado.
package audit

import (
	"strings"
	"time"
)

// Repo são os campos do repositório que os critérios olham (espelho do JSON da REST).
type Repo struct {
	FullName      string     `json:"full_name"`
	Description   string     `json:"description"`
	Homepage      string     `json:"homepage"`
	Topics        []string   `json:"topics"`
	Language      string     `json:"language"`
	PushedAt      *time.Time `json:"pushed_at"`
	License       *License   `json:"license"`
	DefaultBranch string     `json:"default_branch"`
}

// License é a licença que o GitHub reconheceu no repositório (ou nil).
type License struct {
	Key    string `json:"key"`
	Name   string `json:"name"`
	SPDXID string `json:"spdx_id"`
}

// TreeEntry é um arquivo (blob) ou diretório (tree) da árvore do branch padrão.
type TreeEntry struct {
	Path string `json:"path"`
	Type string `json:"type"`
	Size int    `json:"size"`
}

// Tree é a árvore completa do branch padrão. Truncated=true significa que o GitHub
// cortou a resposta (repositórios muito grandes).
type Tree struct {
	Truncated bool        `json:"truncated"`
	Entries   []TreeEntry `json:"tree"`
}

// Readme é o arquivo de README decodificado.
type Readme struct {
	Path    string
	Content string
}

// Commit é um item do histórico (só os campos usados).
type Commit struct {
	SHA    string `json:"sha"`
	Commit struct {
		Message string `json:"message"`
	} `json:"commit"`
}

// Subject devolve a primeira linha da mensagem, sem espaços nas pontas.
func (c Commit) Subject() string {
	s, _, _ := strings.Cut(c.Commit.Message, "\n")
	return strings.TrimSpace(s)
}

// Workflow é o conteúdo de um arquivo em .github/workflows/.
type Workflow struct {
	Path    string
	Content string
}

// Evidence é tudo o que foi obtido do GitHub para um repositório.
//
// Regra para os campos opcionais (Tree, Readme, Commits, Workflows): valor vazio com o
// campo *Err nil significa "não existe" (README ausente, repositório sem commits) e vira
// ponto perdido; *Err preenchido significa "não foi possível obter" (rate limit, rede) e
// os critérios dependentes ficam marcados como não auditados — nunca recebem nota.
type Evidence struct {
	Repo Repo
	Tree *Tree
	// TreeErr: árvore indisponível (nil = obtida ou simplesmente vazia).
	TreeErr    error
	Readme     *Readme
	ReadmeErr  error
	Commits    []Commit
	CommitsErr error
	// Workflows: os que foram lidos com sucesso. WorkflowErr: algum deles falhou ou
	// o teto de leitura foi atingido (o critério "CI roda testes" pode ficar não auditado).
	Workflows   []Workflow
	WorkflowErr error
	Now         time.Time
}

// Check é o resultado de um critério (ou subcritério).
type Check struct {
	ID      string `json:"id"`
	Group   string `json:"group"`
	Label   string `json:"label"`
	Points  int    `json:"points"`
	Max     int    `json:"max"`
	Detail  string `json:"detail"`
	Hint    string `json:"hint,omitempty"`
	Audited bool   `json:"audited"`
}

// Gain é um ponto perdido com a ação para recuperá-lo.
type Gain struct {
	Points int    `json:"points"`
	Label  string `json:"label"`
	Hint   string `json:"hint"`
}

// Result é o diagnóstico completo de um repositório.
type Result struct {
	Repo      string    `json:"repo"`
	Score     int       `json:"score"`
	Color     string    `json:"color"` // green | yellow | red
	Checks    []Check   `json:"checks"`
	Gains     []Gain    `json:"gains"`
	Warnings  []string  `json:"warnings"`
	CheckedAt time.Time `json:"checked_at"`
}

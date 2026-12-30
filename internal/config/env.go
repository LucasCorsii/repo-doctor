// Package config lê as opções de ambiente — a única configuração externa do repo-doctor.
package config

import (
	"os"
	"strings"
)

const (
	// TokenEnv leva o fine-grained PAT opcional (sem ele: 60 req/h; com ele: 5.000/h).
	TokenEnv = "GITHUB_TOKEN"
	// NoColorEnv segue o padrão no-color.org: presente e não vazio desliga as cores.
	NoColorEnv = "NO_COLOR"
)

// Config é o que vem do ambiente.
type Config struct {
	Token   string
	NoColor bool
}

// FromEnv lê as variáveis do processo.
func FromEnv() Config { return FromGetenv(os.Getenv) }

// FromGetenv é a versão testável: recebe a função de leitura.
func FromGetenv(getenv func(string) string) Config {
	return Config{
		Token:   strings.TrimSpace(getenv(TokenEnv)),
		NoColor: getenv(NoColorEnv) != "",
	}
}

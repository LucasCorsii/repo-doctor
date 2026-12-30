package audit

import "sort"

// Cores/faixas do score.
const (
	ColorGreen  = "green"
	ColorYellow = "yellow"
	ColorRed    = "red"
)

// Total soma os pontos de todos os critérios (0 a 100).
func Total(checks []Check) int {
	total := 0
	for _, c := range checks {
		total += c.Points
	}
	return total
}

// Color devolve a faixa do score: green (>=80), yellow (>=50) ou red.
func Color(score int) string {
	switch {
	case score >= scoreGreen:
		return ColorGreen
	case score >= scoreYellow:
		return ColorYellow
	}
	return ColorRed
}

// Gains lista o que fazer para recuperar pontos, do maior impacto para o menor.
// Critérios não auditados ficam de fora (não são ação do usuário, são aviso).
func Gains(checks []Check) []Gain {
	// Fatia vazia (não nil): o JSON de CI promete [] e não null.
	gains := []Gain{}
	for _, c := range checks {
		if c.Audited && c.Points < c.Max && c.Hint != "" {
			gains = append(gains, Gain{Points: c.Max - c.Points, Label: c.Label, Hint: c.Hint})
		}
	}
	sort.SliceStable(gains, func(i, j int) bool { return gains[i].Points > gains[j].Points })
	return gains

}

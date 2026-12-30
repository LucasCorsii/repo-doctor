package config

import "testing"

func TestFromGetenv(t *testing.T) {
	tests := []struct {
		name        string
		env         map[string]string
		wantToken   string
		wantNoColor bool
	}{
		{"sem nada", nil, "", false},
		{"token com espaços é aparado", map[string]string{"GITHUB_TOKEN": "  ghp_x \n"}, "ghp_x", false},
		{"NO_COLOR vazio não desliga", map[string]string{"NO_COLOR": ""}, "", false},
		{"NO_COLOR=1 desliga", map[string]string{"NO_COLOR": "1"}, "", true},
		{"NO_COLOR=0 também desliga (o padrão só olha presença)", map[string]string{"NO_COLOR": "0"}, "", true},
		{"os dois juntos", map[string]string{"GITHUB_TOKEN": "ghp_x", "NO_COLOR": "yes"}, "ghp_x", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := FromGetenv(func(k string) string { return tt.env[k] })
			if got.Token != tt.wantToken || got.NoColor != tt.wantNoColor {
				t.Errorf("= %+v, queria token %q noColor %v", got, tt.wantToken, tt.wantNoColor)
			}
		})
	}
}

func TestFromEnvReadsTheProcessEnvironment(t *testing.T) {
	t.Setenv(TokenEnv, " ghp_do_processo ")
	t.Setenv(NoColorEnv, "1")
	if got := FromEnv(); got.Token != "ghp_do_processo" || !got.NoColor {
		t.Errorf("FromEnv = %+v", got)
	}
	if TokenEnv != "GITHUB_TOKEN" || NoColorEnv != "NO_COLOR" {
		t.Error("nomes das variáveis mudaram — atualizar README e --help")
	}
}

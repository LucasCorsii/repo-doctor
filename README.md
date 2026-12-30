<div align="center">

# repo-doctor

**CLI em Go que diagnostica a saúde de um repositório GitHub.** `repo-doctor check <owner/repo>` devolve um score de 0 a 100 com peso por critério, um relatório colorido no terminal e a lista dos **maiores ganhos** ordenada por impacto. `repo-doctor badge <owner/repo>` gera um SVG estilo shields, pronto para colar no README — desenhado pelo próprio binário, sem serviço externo. Só biblioteca padrão de Go: zero dependências.

[![Go](https://img.shields.io/badge/Go-1.23%2B-00ADD8?logo=go&logoColor=white)](https://go.dev/)
[![License: MIT](https://img.shields.io/badge/License-MIT-green.svg)](LICENSE)
[![repo-doctor: 80/100](badge-exemplo.svg)](#exemplo-real)

**Demo:** o badge acima é saída real da ferramenta aplicada a [`LucasCorsii/prpulse`](https://github.com/LucasCorsii/prpulse) — score medido em 30/12/2026, detalhes em [Exemplo real](#exemplo-real).

<!-- 📸 TODO: rode `repo-doctor check LucasCorsii/prpulse` no terminal, grave um GIF de 10–15 s do relatório colorido e descomente abaixo.
![repo-doctor check rodando no terminal](docs/assets/check.gif)
-->

</div>

## O que é

O repo-doctor responde uma pergunta estreita de propósito: **esse repositório se apresenta como um projeto profissional?** Ele lê só o que o GitHub já expõe pela API — README, licença, workflows, arquivos de teste, descrição, topics, commits, último push e homepage — e transforma isso em nota por critério. O que ele **não** faz é julgar o código: não roda teste, não mede cobertura, não olha lógica. O valor está em ser rápido (uma execução = até 9 requests), transparente (a tabela de pesos está aqui embaixo) e honesto: quando um dado não pode ser lido, o critério é marcado como **não auditado** em vez de receber uma nota chutada. O que fica de fora está em [Limitações](#limitações-o-que-o-repo-doctor-não-faz).

```mermaid
flowchart LR
  CLI["repo-doctor<br/>check · badge"]
  GH["API REST do GitHub<br/>repo · árvore · README · commits · workflows"]
  A["audit<br/>funções puras por critério · soma ponderada"]
  T["Terminal<br/>relatório ANSI + maiores ganhos"]
  J["JSON<br/>para CI"]
  S["Badge SVG<br/>text/template, offline"]
  CLI -->|"GITHUB_TOKEN opcional (60 → 5.000 req/h)"| GH
  GH -->|"evidência por recurso — ou o motivo de não ter"| A
  A --> T
  A --> J
  A --> S
```

## Como usar

Requisitos: Go 1.23+ (para instalar) ou só o binário (para usar).

```bash
go install github.com/LucasCorsii/repo-doctor@latest

# alternativa, sem instalar globalmente:
git clone https://github.com/LucasCorsii/repo-doctor && cd repo-doctor
go build -o repo-doctor .
```

```bash
repo-doctor check LucasCorsii/prpulse              # auditoria completa no terminal
repo-doctor check LucasCorsii/prpulse --json       # mesmo resultado em JSON (para CI)
repo-doctor badge LucasCorsii/prpulse              # SVG do score no stdout
repo-doctor badge LucasCorsii/prpulse --out badge.svg
```

`<owner/repo>` também aceita a URL do GitHub (`https://github.com/owner/repo`, com ou sem `.git`). As flags podem vir antes ou depois do argumento. Erro de uso (comando desconhecido, ref inválida, flag inexistente) mostra a mensagem, aponta para `--help` e sai com código 1.

Códigos de saída: **`0`** quando a auditoria rodou — *inclusive se ficou parcial* (critério não auditado por rate limit: confira `warnings` no JSON ou a seção *Avisos* no texto, porque o score vem subestimado); **`1`** para erro de uso, repositório não encontrado, token recusado, limite estourado antes de ler o repositório ou falha de rede.

### `GITHUB_TOKEN` (opcional)

| | Sem token | Com `GITHUB_TOKEN` |
|---|---|---|
| Limite | 60 req/h por IP (cada `check` usa até 9) | 5.000 req/h |
| Repos privados | não | sim, se o token tiver acesso |

Crie um **fine-grained PAT** em GitHub → Settings → Developer settings, com permissão **Contents: read** apenas nos repositórios desejados, e exporte:

```bash
export GITHUB_TOKEN=github_pat_...
```

Se o limite estourar no meio de uma auditoria, o repo-doctor **para de pedir** (não gasta tempo repetindo o mesmo erro), lista em *Avisos* o que não conseguiu ler e marca os critérios dependentes como não auditados — eles pontuam 0 e aparecem com `?`.

### Cores

Cores só quando a saída é um terminal. `NO_COLOR` (definida e não vazia) desliga, e redirecionar para arquivo ou pipe nunca emite ANSI. O JSON nunca tem cor.

## Critérios e pesos

Peso fixo, soma 100 — um teste falha se alguém mexer num peso. A coluna *Heurística* é literal: é exatamente isso que o código olha.

| Critério | Peso | Heurística (via API do GitHub) |
|---|---|---|
| README | 15 | arquivo existe (5); contém link `http(s)` que não seja imagem/badge (5); ≥3 seções `##` (5) |
| Licença | 10 | `LICENSE`/`LICENCE` na raiz, com ou sem `.md`/`.txt` (5); tipo reconhecido pela API — `spdx_id` ≠ `NOASSERTION` (5) |
| CI | 10 | ≥1 workflow `.yml`/`.yaml` não vazio direto em `.github/workflows/` |
| Testes | 15 | arquivos de teste conforme a linguagem principal — Go `*_test.go`; JS/TS `*.test.*` / `*.spec.*` ou pasta `test(s)/`; Python `test_*.py`; outras linguagens: heurística genérica (10); algum workflow menciona `test`/`tests` ou um runner conhecido — `pytest`, `jest`, `vitest`… (5) |
| Descrição + topics | 10 | descrição não vazia (5); ≥3 topics (5) |
| Commits | 10 | ≥10 commits (5); última mensagem com ≥15 caracteres e que não seja "update"/"fix" isolado (5) |
| Atividade | 15 | último push: <30 dias = 15, <90 = 10, <365 = 5, mais antigo = 0 |
| Deploy/demo | 15 | campo `homepage` preenchido **ou** link no README para `vercel.app`, `netlify.app`, `railway.app`, `onrender.com`, `github.io` (e subdomínios) |

Faixas: **≥80** verde, **50–79** amarelo, **<50** vermelho.

Detalhes que a tabela esconde: imagens de markdown (`![...](...)`, com alt de até um nível de colchetes) e `<img>` em qualquer caixa não contam como link de demo — mas um badge que envolve um link (`[![alt](img)](url)`) mantém o `url`, então um README só de badges ligados ainda pontua (é heurística, e o exemplo real abaixo mostra isso); títulos `##` aceitam até 3 espaços de indentação (CommonMark) — 4 ou mais é bloco de código; "menciona teste" casa `test` como palavra — senão `setup-go@latest` daria falso positivo; `node_modules/`, `vendor/` e `testdata/` são ignorados na busca por testes, e source maps (`.map`) e `.d.ts` não contam; subpastas de `.github/workflows/` não são workflow (o GitHub não as executa); só os 5 primeiros workflows são lidos (um request cada), com aviso quando o teto é atingido; arquivo acima de 1 MB vem sem conteúdo da API e é tratado como **não lido** (critério não auditado), nunca como vazio.

## Exemplo real

Saída de `repo-doctor check LucasCorsii/prpulse` em 30/12/2026:

```text
repo-doctor · LucasCorsii/prpulse

Score 80/100  [████████████████░░░░]

  ✓ README existe             5/5   README.md
  ✓ README com link http(s)   5/5   https://nodejs.org/
  ✓ README com seções ##      5/5   14 seções ##
  ✓ Arquivo de licença        5/5   LICENSE
  ✓ Tipo de licença           5/5   MIT
  ✓ CI                       10/10  1 workflow: ci.yml
  ✓ Arquivos de teste        10/10  21 arquivos de teste (JS/TS: *.test.* / *.spec.* ou pasta test(s)/)
  ✓ CI roda testes            5/5   ci.yml menciona testes
  ✓ Descrição                 5/5   Bot self-hosted de code review: webhook do GitHub -> heurís…
  ✗ Topics                    0/5   0 topics (mínimo 3)
  ✓ Commits                   5/5   10+ commits
  ✓ Última mensagem           5/5   última: "Merge pull request #1 from LucasCorsii/qa/suite-adversarial"
  ✓ Atividade                15/15  último push hoje
  ✗ Deploy/demo               0/15  sem homepage e sem link de deploy no README

Maiores ganhos (por impacto)
  +15  Deploy/demo — Publique um demo e preencha o campo homepage ou link no README (vercel.app, netlify.app, railway.app, onrender.com, github.io)
  +5   Topics — Adicione pelo menos 3 topics (About → Manage topics)
```

"Maiores ganhos" é a lista do que fazer, do que rende mais para o que rende menos — cada item é um critério auditado que perdeu pontos, com a ação para recuperar. Critérios não auditados não entram nessa lista (não são ação do usuário, são aviso).

Com `--json`, o mesmo resultado em formato estável para CI:

```json
{
  "repo": "LucasCorsii/prpulse",
  "score": 80,
  "color": "green",
  "checks": [
    { "id": "topics", "group": "Descrição + topics", "label": "Topics", "points": 0, "max": 5,
      "detail": "0 topics (mínimo 3)", "hint": "Adicione pelo menos 3 topics (About → Manage topics)", "audited": true }
  ],
  "gains":   [ { "points": 15, "label": "Deploy/demo", "hint": "Publique um demo e …" } ],
  "warnings": [],
  "checked_at": "2026-12-30T03:52:19Z"
}
```

## Decisões técnicas

**Só stdlib, zero dependências.** Por três motivos. **Portabilidade do binário:** é um arquivo só, instalável com `go install` de qualquer lugar — sem `go.sum`, sem cadeia de dependências para auditar, sem superfície de supply chain. **Aprendizado dos idiomas da linguagem:** sem cobra, o `flag` resolve o parsing (inclusive flag depois do argumento); sem lipgloss, ANSI são cinco códigos escritos à mão; sem cliente de API, `net/http` + `encoding/json` em cinco endpoints; sem framework de teste, `httptest` e tabelas. É o jeito Go de fazer, praticado até o fim. **Custo zero de manutenção de dependências:** nada para atualizar, nada que quebre por baixo dos pés. O preço é não ter autocompletion nem tema — para uma CLI de dois comandos, troca boa.

**Heurística declarada: nota alta ≠ projeto bom.** Os critérios olham artefatos (arquivos existem, mensagens têm tamanho, datas são recentes), não lógica. Um README enxuto e um projeto excelente podem ter nota baixa; um repositório vazio com bom marketing pode ter nota alta. O score mede *apresentação de profissionalismo*, e é assim que ele tem que ser lido. Tudo que o código olha está na tabela acima — nada escondido.

**Badge offline via `text/template`.** O shields.io não conhece o score do repo-doctor e dependeria de um serviço externo para desenhar um retângulo. O SVG é um template no binário: dois retângulos e quatro `<text>`, zero rede, pode ser commitado no próprio repositório, e o layout segue a paleta flat do shields para parecer nativo em qualquer README.

**Funções puras + table-driven tests.** `internal/audit` não faz I/O: cada critério é uma função de `Evidence → []Check`, e `Run` concatena. Isso permite testar cada heurística com dados sintéticos em tabelas (positivo, negativo, borda), com `time.Time` injetado — as fronteiras de 30/90/365 dias são testadas no nanossegundo. A borda de rede é um pacote só (`internal/github`), exercitado com `httptest` servindo JSON sintético: o `check` roda de ponta a ponta sem rede.

**Token opcional com degradação honesta.** Sem token funciona, com token vai mais longe. O que não pode acontecer é inventar nota: um recurso ilegível vira `*Err` na `Evidence`, o critério dependente nasce `audited: false` e a razão vai para `warnings`. E um erro que certamente se repete (rate limit, token recusado, rede caída) interrompe as buscas seguintes em vez de gastar mais uma dezena de segundos repetindo a mesma falha. A regra vale para os casos que a API cria de verdade: um `200` sem `full_name` é erro fatal (não há repositório lido), e `encoding: "none"` (arquivo acima de 1 MB) é "não lido", não "arquivo vazio". E o aviso só diz "os critérios dependentes não foram auditados" quando algum de fato ficou assim.

**O relatório sanitiza tudo que vem do repositório.** Descrição, homepage, nome de workflow, link do README e mensagem de commit são dados de terceiros. Sem cor, o terminal não pode receber ANSI de jeito nenhum — e um repositório malicioso não pode limpar a tela, mudar o título da janela nem forjar uma linha do diagnóstico com uma quebra de linha na descrição. `render` troca runas de controle por espaço e remove caracteres de formato (bidi, largura zero) antes de imprimir; o JSON preserva o dado, escapado pelo `encoding/json`, para quem quiser analisar.

**Poucos requests por execução.** Uma auditoria = 1 (repo) + 1 (árvore recursiva) + 1 (README) + 1 (commits, `per_page=10` porque só decidimos "≥10") + N workflows (≤5). A API de contents devolve o conteúdo em base64 **com quebras de linha** a cada 60 colunas — o decoder padrão rejeita, então o cliente limpa antes de decodificar.

**Flags depois do argumento.** A spec pede `check <owner/repo> --json`; o pacote `flag` do Go para no primeiro posicional. `main` retoma o parsing a cada posicional em vez de reordenar args à mão.

**Detalhes de heurística escolhidos.** `*.spec.*` conta para JS/TS porque é o mesmo idioma de teste, e a spec original cita só `*.test.*`. Linguagens fora de Go/JS/TS/Python usam uma heurística genérica declarada (em vez de zerar a nota de testes sem dizer por quê). E o commit de merge não é tratado de forma especial — "Merge pull request #12 de x/y" tem ≥15 caracteres e conta como descritivo, o que é discutível e está em [Limitações](#limitações-o-que-o-repo-doctor-não-faz).

**Tabela de pesos testada.** A soma dos pesos é um teste: mexeu num peso sem ajustar outro, a suíte quebra.

**Só `github.com`.** Não há suporte a GitHub Enterprise Server (`GITHUB_API_URL` customizada) no MVP.

## Limitações — o que o repo-doctor não faz

- **É heurística.** Artefatos não são qualidade: não olha o código por dentro, não executa os testes que conta, não mede cobertura.
- **Sem token, lotes grandes batem no rate limit.** 60 req/h anônimo e cada `check` usa até 9 requests — um pouco mais de 6 auditorias por hora sem token.
- **Um repo por vez no MVP.** Não há `profile <user>` para auditar todos os repos de um usuário em tabela.
- **Badge é uma foto.** O SVG é estático: reflete o score do momento em que foi gerado e precisa ser regenerado para atualizar.
- **Só a linguagem principal decide a heurística de testes.** Um monorepo Go + TS é avaliado pela linguagem com mais bytes no branch padrão.
- **Merge commits contam como mensagem descritiva.** "Merge pull request #12 de x/y" passa no critério de ≥15 caracteres.
- **"Initial commit" perde 5 pontos.** Tem 14 caracteres e a regra da spec é ≥15 — é o commit mais comum de um repositório novo. O comportamento atual está fixado por teste; mudar é decisão de spec.
- **Alt de imagem com mais de um nível de colchetes** (`![a [b [c]]](url)`) pode contar como link: a regex aceita um nível, não colchetes balanceados em profundidade arbitrária.
- **Repositórios gigantes vêm truncados da API.** A árvore recursiva corta em 100 mil entradas / 7 MB; o relatório avisa, mas a busca por testes pode ficar incompleta.
- **Só os 5 primeiros workflows são lidos.** Um `test` no sexto workflow não é visto (com aviso).
- **Não há `--fix`** com sugestões acionáveis — os "maiores ganhos" são texto, não patches.
- **Não há saída SARIF/Check Run** para bloquear PR automaticamente.
- **Só `github.com`** (sem GitHub Enterprise Server).
- **Badge não marca auditoria parcial.** Se algum critério ficou não auditado, o score do SVG vem subestimado e o desenho fica idêntico ao de uma auditoria completa — o aviso vai só no stderr. Confira os avisos antes de commitar o badge.
- **Console legado do Windows.** A cor depende de o terminal interpretar ANSI: Windows Terminal interpreta; `cmd.exe` ou PowerShell 5.1 no console antigo podem mostrar os códigos como texto. `NO_COLOR=1` desliga a cor.

## Roadmap

- **Fase 2** — `profile <user>`: audita todos os repos públicos de um usuário em uma tabela + configuração por arquivo.
- **Fase 3** — `--fix`: sugestões acionáveis com links diretos (abra o About, edite o README) e opção de abrir uma issue com o checklist.
- **Fase 4** — integração com cobertura de testes (Codecov) e detecção de dependências desatualizadas.

## Desenvolvimento

```bash
go build ./...      # compila
go vet ./...        # análise estática
gofmt -l .          # tem que imprimir nada
go test ./...       # unitários por critério + integração com httptest + suíte adversarial, sem rede
```

Os quatro comandos rodam no CI em todo push e PR, com `go test -race` (`.github/workflows/ci.yml`). O detector de corrida exige cgo/gcc, que o runner Linux tem e esta máquina Windows não tem — por isso a suíte de concorrência só é verificada de verdade no CI.

```text
main.go                 parsing de args (flag depois do posicional) + despacho; Collector é a interface injetável
internal/audit/         lógica pura: types.go (Evidence/Check/Result), criteria.go (um critério por função), score.go (soma, cor, ganhos)
internal/github/        client.go — a única rede do projeto; erros classificados (404, 401, rate limit, rede)
internal/render/        terminal.go (relatório ANSI sanitizado, NO_COLOR/TTY), badge.go (SVG via text/template)
internal/config/        env.go (GITHUB_TOKEN e NO_COLOR)
tests/qa/               suíte QA adversarial, caixa-preta (só API exportada): coerência do score em 81 estados,
                        injeção de terminal, redirect com token, escaping de caminho, limites
```

## Licença

MIT — [Lucas Sanchez Corsi](LICENSE)

package api

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"
)

// TestGenerateAPIDoc writes docs/API.md from the route table when HEXARCH_GEN_DOCS=1.
// It always checks that every route has a summary and a role.
func TestGenerateAPIDoc(t *testing.T) {
	a := setupApp(t)
	s := New(a, nil, "doc")
	rs := s.Routes()
	var b strings.Builder
	b.WriteString("# HexArch REST API\n\nGenerated from the route table in `internal/api/routes.go` (`HEXARCH_GEN_DOCS=1 go test ./internal/api -run GenerateAPIDoc`). The live, always-current version is served at `/api/docs` and `/api/openapi.json`.\n\n")
	b.WriteString("## Basics\n\n- Base path: `/api/v1`. JSON in, JSON out. Errors: `{\"error\": \"message\", \"status\": 409}`.\n- Sign in: `POST /api/v1/auth/login` sets the `hx_session` cookie (browser). Browser calls that change data must also send header `X-HexArch: 1` (CSRF guard).\n- Scripts: create a token (`POST /api/v1/me/tokens`, or the Users page) and send `Authorization: Bearer hxa_...`. Tokens act as their user.\n- Roles: `admin` (everything), `standard` (read and write projects they are granted), `auditor` (read only, plus audit log). Project access is per user: `none`, `read`, `write`.\n- Status codes: 400 bad input, 401 not signed in, 403 not allowed, 404 not found, 409 conflict (standby, frozen, no space, wrong state).\n- Uploads: `POST /files?project=P&name=file.ext` with the raw bytes as body. For big or flaky links use the resumable flow: `POST /uploads`, then `PUT /uploads/{id}` chunks with `X-Offset`, then `POST /uploads/{id}/complete`.\n- Downloads support HTTP `Range`. Reads fail over to another copy automatically.\n\n")
	curl := "```bash\n# sign in and keep the token\nTOKEN=$(curl -sk -X POST https://HOST:8443/api/v1/auth/login -d '{\"name\":\"admin\",\"password\":\"...\"}' | jq -r .token)\n# upload\ncurl -sk -H \"Authorization: Bearer $TOKEN\" --data-binary @scan.tif 'https://HOST:8443/api/v1/files?project=Survey&name=scan.tif&tags=a,b'\n# search\ncurl -sk -H \"Authorization: Bearer $TOKEN\" 'https://HOST:8443/api/v1/search?q=scan&limit=10'\n```\n\n"
	b.WriteString("## Example\n\n" + curl)
	by := map[string][]Route{}
	var tags []string
	for _, r := range rs {
		if _, ok := by[r.Tag]; !ok {
			tags = append(tags, r.Tag)
		}
		by[r.Tag] = append(by[r.Tag], r)
		if r.Summary == "" || r.Role == "" || r.Tag == "" {
			t.Errorf("route %s %s lacks summary, role or tag", r.Method, r.Path)
		}
	}
	sort.Strings(tags)
	for _, tg := range tags {
		fmt.Fprintf(&b, "## %s\n\n| Method | Path | Role | Description |\n|---|---|---|---|\n", tg)
		for _, r := range by[tg] {
			extra := ""
			if len(r.Params) > 0 {
				extra += " Query: `" + strings.Join(r.Params, "`, `") + "`."
			}
			if r.Body != "" {
				extra += " Body: `" + r.Body + "`."
			}
			fmt.Fprintf(&b, "| %s | `%s` | %s | %s%s |\n", r.Method, r.Path, r.Role, r.Summary, extra)
		}
		b.WriteString("\n")
	}
	if os.Getenv("HEXARCH_GEN_DOCS") == "1" {
		os.MkdirAll("../../docs", 0o755)
		if err := os.WriteFile("../../docs/API.md", []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if len(rs) < 60 {
		t.Fatalf("only %d routes", len(rs))
	}
}

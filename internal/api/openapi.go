package api

import "strings"

// OpenAPI builds the OpenAPI 3 document from the route table.
func (s *Server) OpenAPI() map[string]any {
	paths := map[string]any{}
	for _, rt := range s.routes {
		p := strings.TrimPrefix(rt.Path, "")
		item, _ := paths[p].(map[string]any)
		if item == nil {
			item = map[string]any{}
			paths[p] = item
		}
		var params []any
		for _, seg := range strings.Split(p, "/") {
			if strings.HasPrefix(seg, "{") {
				params = append(params, map[string]any{"name": strings.Trim(seg, "{}"), "in": "path", "required": true, "schema": map[string]any{"type": "string"}})
			}
		}
		for _, q := range rt.Params {
			params = append(params, map[string]any{"name": q, "in": "query", "schema": map[string]any{"type": "string"}})
		}
		op := map[string]any{"summary": rt.Summary, "tags": []string{rt.Tag}, "parameters": params,
			"description": "Required role: " + rt.Role + ".",
			"responses":   map[string]any{"200": map[string]any{"description": "OK"}, "401": map[string]any{"description": "Not signed in"}, "403": map[string]any{"description": "Not allowed"}, "default": map[string]any{"description": "Error object {error,status}"}}}
		if rt.Role == Public {
			op["security"] = []any{}
		}
		if rt.Body != "" {
			op["requestBody"] = map[string]any{"description": rt.Body, "content": map[string]any{"application/json": map[string]any{"schema": map[string]any{"type": "object"}}}}
		}
		item[strings.ToLower(rt.Method)] = op
	}
	return map[string]any{
		"openapi": "3.0.3",
		"info":    map[string]any{"title": "HexArch API", "version": s.Version, "description": "Archival storage API. Sign in with POST /api/v1/auth/login (cookie) or create an API token and send 'Authorization: Bearer hxa_...'."},
		"servers": []any{map[string]any{"url": "/"}},
		"paths":   paths,
		"components": map[string]any{"securitySchemes": map[string]any{
			"bearer": map[string]any{"type": "http", "scheme": "bearer"},
			"cookie": map[string]any{"type": "apiKey", "in": "cookie", "name": "hx_session"}}},
		"security": []any{map[string]any{"bearer": []any{}}, map[string]any{"cookie": []any{}}},
	}
}

// Routes exposes the table for the generated API.md.
func (s *Server) Routes() []Route { return s.routes }

const docsHTML = `<!doctype html><html><head><meta charset="utf-8"><title>HexArch API</title>
<meta name="viewport" content="width=device-width,initial-scale=1">
<style>
:root{color-scheme:dark light}body{font:14px/1.5 system-ui,sans-serif;margin:0;background:#0b1020;color:#e6e9f5}
header{padding:24px 32px;background:linear-gradient(120deg,#1b2a6b,#0b1020);border-bottom:1px solid #26305a}
h1{margin:0;font-size:22px}main{max-width:980px;margin:0 auto;padding:24px}
h2{margin:28px 0 8px;color:#8fb4ff}.r{display:flex;gap:10px;align-items:center;padding:8px 12px;border:1px solid #26305a;border-radius:10px;margin:6px 0;background:#10173a}
.m{font:700 11px monospace;padding:3px 7px;border-radius:6px;min-width:46px;text-align:center;color:#06101f}
.GET{background:#5ee0a0}.POST{background:#6ab0ff}.PUT{background:#ffc857}.DELETE{background:#ff7a8a}
code{font-family:ui-monospace,monospace;color:#cfe0ff}.s{color:#9aa4c7;flex:1}.role{font-size:11px;color:#ffc857}.p{color:#7f8bb8;font-size:12px}
</style></head><body><header><h1>HexArch API</h1><div class="s">Generated from the running server. Raw spec: <a style="color:#8fb4ff" href="/api/openapi.json">/api/openapi.json</a></div></header><main id="m">loading...</main>
<script>
fetch('/api/openapi.json').then(r=>r.json()).then(d=>{
const tags={};
for(const [p,ops] of Object.entries(d.paths))for(const [m,o] of Object.entries(ops)){(tags[o.tags[0]]=tags[o.tags[0]]||[]).push([m.toUpperCase(),p,o])}
let h='<p>Auth: <code>POST /api/v1/auth/login</code> sets a cookie; for scripts create a token and send <code>Authorization: Bearer hxa_...</code>. Errors are <code>{"error","status"}</code>.</p>';
for(const [t,l] of Object.entries(tags)){h+='<h2>'+t+'</h2>';for(const [m,p,o] of l){
const q=(o.parameters||[]).filter(x=>x['in']=='query').map(x=>x.name).join(', ');
h+='<div class="r"><span class="m '+m+'">'+m+'</span><code>'+p+'</code><span class="s">'+o.summary+(q?'<div class="p">query: '+q+'</div>':'')+(o.requestBody?'<div class="p">body: '+o.requestBody.description+'</div>':'')+'</span><span class="role">'+o.description.replace('Required role: ','').replace('.','')+'</span></div>'}}
document.getElementById('m').innerHTML=h})
</script></body></html>`

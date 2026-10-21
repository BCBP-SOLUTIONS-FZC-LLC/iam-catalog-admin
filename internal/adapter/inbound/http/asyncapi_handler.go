package http

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"sort"
	"strings"
	"sync"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/gincommon"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/problem"
	"github.com/gin-gonic/gin"
	"go.yaml.in/yaml/v3"
)

// asyncSpecOnce caches the parsed AsyncAPI spec after the first request.
// The spec bytes are embedded at compile time so re-parsing on every hit
// is unnecessary.
var (
	asyncSpecOnce sync.Once
	asyncSpecVal  *asyncCatalogSpec
	asyncSpecErr  error
)

func loadAsyncCatalogSpec(raw []byte) (*asyncCatalogSpec, error) {
	asyncSpecOnce.Do(func() {
		asyncSpecVal, asyncSpecErr = parseAsyncCatalogSpec(raw)
	})
	return asyncSpecVal, asyncSpecErr
}

func parseAsyncCatalogSpec(raw []byte) (*asyncCatalogSpec, error) {
	var s asyncCatalogSpec
	if err := yaml.Unmarshal(raw, &s); err != nil {
		return nil, fmt.Errorf("parse AsyncAPI spec: %w", err)
	}
	return &s, nil
}

// ── minimal YAML model (only what the renderer uses) ─────────────────────────

type asyncCatalogSpec struct {
	AsyncAPI   string                 `yaml:"asyncapi"`
	Info       asyncCatalogInfo       `yaml:"info"`
	Components asyncCatalogComponents `yaml:"components"`
}

type asyncCatalogInfo struct {
	Title       string `yaml:"title"`
	Version     string `yaml:"version"`
	Description string `yaml:"description"`
}

type asyncCatalogComponents struct {
	Messages map[string]asyncCatalogMessage `yaml:"messages"`
	Schemas  map[string]asyncCatalogSchema  `yaml:"schemas"`
}

type asyncCatalogMessage struct {
	Name     string           `yaml:"name"`
	Title    string           `yaml:"title"`
	Summary  string           `yaml:"summary"`
	Payload  asyncCatalogRef  `yaml:"payload"`
	Examples []asyncCatalogEx `yaml:"examples"`
}

type asyncCatalogRef struct {
	Ref string `yaml:"$ref"`
}

type asyncCatalogEx struct {
	Name    string `yaml:"name"`
	Summary string `yaml:"summary"`
	Payload any    `yaml:"payload"`
}

type asyncCatalogSchema struct {
	Description string                      `yaml:"description"`
	Required    []string                    `yaml:"required"`
	Properties  map[string]asyncCatalogProp `yaml:"properties"`
}

type asyncCatalogProp struct {
	Type        string   `yaml:"type"`
	Format      string   `yaml:"format"`
	Description string   `yaml:"description"`
	Const       string   `yaml:"const"`
	Enum        []string `yaml:"enum"`
}

// ── handler ──────────────────────────────────────────────────────────────────

// asyncAPICatalogHandler serves the browsable AsyncAPI event catalog at
// GET /asyncapi. The raw YAML spec is served at GET /asyncapi.yaml.
type asyncAPICatalogHandler struct {
	specBytes   []byte
	environment string
}

func newAsyncAPICatalogHandler(specBytes []byte, environment string) *asyncAPICatalogHandler {
	return &asyncAPICatalogHandler{specBytes: specBytes, environment: environment}
}

func (h *asyncAPICatalogHandler) handle(c *gin.Context) {
	spec, err := loadAsyncCatalogSpec(h.specBytes)
	if err != nil {
		gincommon.AbortWithProblem(c, problem.NewInternalError(err))
		return
	}
	var buf bytes.Buffer
	renderAsyncCatalogPage(&buf, spec, h.environment)
	c.Header("Content-Type", "text/html; charset=utf-8")
	c.String(http.StatusOK, buf.String())
}

// ── renderer ─────────────────────────────────────────────────────────────────

func renderAsyncCatalogPage(w *bytes.Buffer, s *asyncCatalogSpec, env string) {
	w.WriteString(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>`)
	w.WriteString(html.EscapeString(s.Info.Title))
	w.WriteString(` — AsyncAPI</title>
<link rel="preconnect" href="https://fonts.googleapis.com">
<link href="https://fonts.googleapis.com/css2?family=Poppins:wght@300;400;500;600;700&display=swap" rel="stylesheet">
<style>
:root{--bg:#000;--surface:#0d0d0d;--border:rgba(132,38,176,.25);--accent:#bd0283;--text:#fff;--muted:#9ca3af;--code:#e879f9;--yellow:#f59e0b;--red:#ec4b3c;--green:#22c55e}
*{box-sizing:border-box;margin:0;padding:0}
body{font-family:"Poppins",sans-serif;background:var(--bg);color:var(--text);min-height:100vh;font-size:14px}
a{color:var(--accent);text-decoration:none}
.hdr{background:#000;border-bottom:2px solid;border-image:linear-gradient(to right,#8426b0 3%,#bd0283 47%,#ec4b3c 98%) 1;padding:1rem 1.5rem;display:flex;align-items:center;gap:1rem;position:sticky;top:0;z-index:10}
.hdr h1{font-size:1.1rem;font-weight:700;background:linear-gradient(to right,#8426b0 3%,#bd0283 47%,#ec4b3c 98%);-webkit-background-clip:text;-webkit-text-fill-color:transparent;background-clip:text}
.hdr .meta{color:var(--muted);font-size:.78rem;margin-top:2px}
.lnk{display:inline-flex;align-items:center;gap:.4rem;font-size:.78rem;padding:.25rem .65rem;border:1px solid rgba(189,2,131,.35);border-radius:5px;transition:all .15s}
.lnk:hover{background:rgba(189,2,131,.1)}
.env{font-size:.66rem;padding:1px 7px;border-radius:10px;font-weight:600;background:rgba(34,197,94,.15);color:var(--green);border:1px solid rgba(34,197,94,.3)}
.layout{display:flex;min-height:calc(100vh - 57px)}
.sb{width:210px;min-width:210px;background:#050505;border-right:1px solid var(--border);padding:1rem 0;position:sticky;top:57px;height:calc(100vh - 57px);overflow-y:auto}
.sb-lbl{padding:.3rem 1rem;font-size:.64rem;font-weight:700;text-transform:uppercase;letter-spacing:.08em;color:var(--muted)}
.sb a{display:block;padding:.28rem 1rem .28rem 1.25rem;color:#d1d5db;font-size:.78rem;border-left:2px solid transparent;transition:all .12s}
.sb a:hover{color:var(--accent);border-left-color:#8426b0}
.content{flex:1;padding:2rem;max-width:860px}
.sec{margin-bottom:2.5rem;scroll-margin-top:72px}
.sec-title{font-size:.95rem;font-weight:700;background:linear-gradient(to right,#8426b0 3%,#bd0283 47%,#ec4b3c 98%);-webkit-background-clip:text;-webkit-text-fill-color:transparent;background-clip:text;margin-bottom:1rem;padding-bottom:.4rem;border-bottom:1px solid var(--border)}
.card{background:var(--surface);border:1px solid rgba(132,38,176,.3);border-radius:8px;overflow:hidden;margin-bottom:1rem;position:relative;scroll-margin-top:72px}
.card::before{content:'';position:absolute;top:0;left:0;right:0;height:2px;background:linear-gradient(to right,#8426b0 3%,#bd0283 47%,#ec4b3c 98%)}
.ch{padding:.7rem 1rem;border-bottom:1px solid var(--border);display:flex;align-items:center;gap:.6rem;flex-wrap:wrap}
.ct{font-weight:600;font-size:.88rem}
.cs{color:var(--muted);font-size:.78rem;margin-top:2px}
.cb{padding:1rem}
.pub{background:linear-gradient(to right,#8426b0,#bd0283);color:#fff;padding:2px 8px;border-radius:4px;font-size:.68rem;font-weight:700}
.info-box{background:var(--surface);border:1px solid var(--border);border-radius:8px;padding:1.2rem;white-space:pre-wrap;font-size:.78rem;line-height:1.7;color:#d1d5db;max-height:220px;overflow-y:auto}
.pt{width:100%;border-collapse:collapse;font-size:.76rem}
.pt th{background:#0a0a0a;padding:.4rem .65rem;text-align:left;color:var(--muted);font-weight:600;border-bottom:1px solid var(--border)}
.pt td{padding:.4rem .65rem;border-bottom:1px solid rgba(132,38,176,.1);vertical-align:top}
.pt tr:last-child td{border-bottom:none}
.pn{font-family:monospace;color:var(--code);font-size:.76rem}
.pty{color:var(--yellow);font-size:.7rem;font-family:monospace}
.prq{color:var(--red);font-size:.66rem;font-weight:700}
.pd{color:var(--muted);font-size:.74rem;max-width:360px}
.ev{display:flex;flex-wrap:wrap;gap:4px;margin-top:4px}
.ev span{background:#0d0d0d;border:1px solid rgba(132,38,176,.4);border-radius:4px;padding:1px 6px;font-family:monospace;font-size:.68rem;color:#e879f9}
.ex-blk{background:#0a0a0a;border:1px solid var(--border);border-radius:6px;padding:.7rem;font-family:monospace;font-size:.74rem;white-space:pre-wrap;overflow-x:auto;color:#d1d5db;max-height:220px;overflow-y:auto;margin-top:.4rem}
.ex-lbl{color:var(--muted);font-size:.7rem;margin-bottom:.25rem;font-weight:600}
hr.dv{margin:.7rem 0;border:none;border-top:1px solid var(--border)}
</style>
</head>
<body>
`)

	// header
	fmt.Fprintf(w, `<div class="hdr">
  <div>
    <h1>%s</h1>
    <div class="meta">v%s &nbsp;·&nbsp; AsyncAPI %s &nbsp;·&nbsp; <span class="env">%s</span></div>
  </div>
  <div style="margin-left:auto;display:flex;gap:.5rem;align-items:center">
    <a class="lnk" href="/asyncapi.yaml">⬇ asyncapi.yaml</a>
    <a class="lnk" href="/swagger/index.html">REST API</a>
  </div>
</div>
`, html.EscapeString(s.Info.Title), html.EscapeString(s.Info.Version),
		html.EscapeString(s.AsyncAPI), html.EscapeString(env))

	w.WriteString(`<div class="layout">`)

	// sidebar
	w.WriteString(`<nav class="sb">
  <div class="sb-lbl">Overview</div>
  <a href="#overview">Service info</a>
`)
	if len(s.Components.Messages) > 0 {
		w.WriteString(`  <div class="sb-lbl" style="margin-top:.5rem">Published events</div>`)
		for name, msg := range s.Components.Messages {
			anchor := "msg-" + asyncSanitizeID(name)
			w.WriteString(`  <a href="#` + html.EscapeString(anchor) + `">` + html.EscapeString(asyncMsgName(msg, name)) + `</a>` + "\n")
		}
	}
	schemaNames := asyncSortedStrings(s.Components.Schemas)
	if len(schemaNames) > 0 {
		w.WriteString(`  <div class="sb-lbl" style="margin-top:.5rem">Schemas</div>`)
		for _, sn := range schemaNames {
			w.WriteString(`  <a href="#schema-` + html.EscapeString(asyncSanitizeID(sn)) + `">` + html.EscapeString(sn) + `</a>` + "\n")
		}
	}
	w.WriteString(`</nav>`)

	// main content
	w.WriteString(`<main class="content">`)

	// overview section
	w.WriteString(`<div class="sec" id="overview"><div class="sec-title">Service info</div>`)
	if s.Info.Description != "" {
		fmt.Fprintf(w, `<div class="info-box">%s</div>`, html.EscapeString(s.Info.Description))
	}
	w.WriteString(`</div>`)

	// published events section
	w.WriteString(`<div class="sec"><div class="sec-title">Published events</div>`)
	if len(s.Components.Messages) == 0 {
		w.WriteString(`<p style="color:var(--muted)">This service publishes zero events.</p>`)
	}
	for name, msg := range s.Components.Messages {
		anchor := "msg-" + asyncSanitizeID(name)
		w.WriteString(`<div class="card" id="` + html.EscapeString(anchor) + `">`)
		w.WriteString(`<div class="ch"><span class="pub">PUBLISH</span>`)
		fmt.Fprintf(w, `<div><div class="ct">%s</div><div class="cs">%s</div></div></div>`,
			html.EscapeString(asyncMsgName(msg, name)), html.EscapeString(msg.Summary))
		w.WriteString(`<div class="cb">`)
		if schemaName := asyncRefName(msg.Payload.Ref); schemaName != "" {
			asyncRenderSchemaRef(w, schemaName, s.Components.Schemas)
		}
		if len(msg.Examples) > 0 {
			w.WriteString(`<hr class="dv">`)
			for _, ex := range msg.Examples {
				fmt.Fprintf(w, `<div class="ex-lbl">Example: %s</div>`, html.EscapeString(ex.Name))
				if ex.Summary != "" {
					fmt.Fprintf(w, `<div style="color:var(--muted);font-size:.74rem;margin-bottom:.25rem">%s</div>`, html.EscapeString(ex.Summary))
				}
				if ex.Payload != nil {
					b, _ := json.MarshalIndent(ex.Payload, "", "  ")
					fmt.Fprintf(w, `<div class="ex-blk">%s</div>`, html.EscapeString(string(b)))
				}
			}
		}
		w.WriteString(`</div></div>`)
	}
	w.WriteString(`</div>`)

	// schemas section
	if len(schemaNames) > 0 {
		w.WriteString(`<div class="sec"><div class="sec-title">Schemas</div>`)
		for _, sn := range schemaNames {
			schema := s.Components.Schemas[sn]
			anchor := "schema-" + asyncSanitizeID(sn)
			w.WriteString(`<div class="card" id="` + html.EscapeString(anchor) + `">`)
			fmt.Fprintf(w, `<div class="ch"><div class="ct">%s</div><div class="cs">%s</div></div>`,
				html.EscapeString(sn), html.EscapeString(schema.Description))
			w.WriteString(`<div class="cb">`)
			asyncRenderPropTable(w, schema)
			w.WriteString(`</div></div>`)
		}
		w.WriteString(`</div>`)
	}

	w.WriteString(`</main></div></body></html>`)
}

func asyncRenderSchemaRef(w *bytes.Buffer, schemaName string, schemas map[string]asyncCatalogSchema) {
	schema, ok := schemas[schemaName]
	if !ok {
		return
	}
	fmt.Fprintf(w, `<div style="font-size:.75rem;color:var(--muted);margin-bottom:.5rem">Schema: <span style="color:var(--code);font-family:monospace">%s</span></div>`, html.EscapeString(schemaName))
	asyncRenderPropTable(w, schema)
}

func asyncRenderPropTable(w *bytes.Buffer, schema asyncCatalogSchema) {
	if len(schema.Properties) == 0 {
		return
	}
	required := map[string]bool{}
	for _, r := range schema.Required {
		required[r] = true
	}
	w.WriteString(`<table class="pt"><thead><tr><th>Field</th><th>Type</th><th>Required</th><th>Description</th></tr></thead><tbody>`)
	for _, pname := range asyncSortedProps(schema.Properties) {
		prop := schema.Properties[pname]
		req := ""
		if required[pname] {
			req = `<span class="prq">required</span>`
		}
		typStr := prop.Type
		if prop.Format != "" {
			typStr += " (" + prop.Format + ")"
		}
		desc := prop.Description
		if prop.Const != "" {
			desc += ` <span style="color:var(--code);font-family:monospace">` + html.EscapeString(prop.Const) + `</span>`
		}
		enumHTML := ""
		if len(prop.Enum) > 0 {
			enumHTML = `<div class="ev">`
			for _, ev := range prop.Enum {
				enumHTML += `<span>` + html.EscapeString(ev) + `</span>`
			}
			enumHTML += `</div>`
		}
		fmt.Fprintf(w, `<tr><td><span class="pn">%s</span></td><td><span class="pty">%s</span></td><td>%s</td><td><span class="pd">%s%s</span></td></tr>`,
			html.EscapeString(pname), html.EscapeString(typStr), req, desc, enumHTML)
	}
	w.WriteString(`</tbody></table>`)
}

// asyncRefName returns the last path segment of a $ref (strings.Split
// always returns at least one element, so the index is safe).
func asyncRefName(ref string) string {
	parts := strings.Split(ref, "/")
	return parts[len(parts)-1]
}

func asyncMsgName(msg asyncCatalogMessage, fallback string) string {
	if msg.Title != "" {
		return msg.Title
	}
	if msg.Name != "" {
		return msg.Name
	}
	return fallback
}

func asyncSanitizeID(s string) string {
	return strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			return r
		}
		return '-'
	}, s)
}

func asyncSortedStrings(m map[string]asyncCatalogSchema) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func asyncSortedProps(m map[string]asyncCatalogProp) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

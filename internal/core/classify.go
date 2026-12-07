package core

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

var defaultTypeMap = map[string][]string{
	"Video":       {"mp4", "avi", "mkv", "mov", "mxf", "wmv", "mpg", "mpeg", "m4v", "cine", "cih", "mraw"},
	"Image":       {"jpg", "jpeg", "png", "tif", "tiff", "bmp", "gif", "cr2", "cr3", "nef", "arw", "dng", "heic", "webp", "dcm"},
	"Audio":       {"mp3", "wav", "aac", "flac", "m4a", "wma", "ogg"},
	"Document":    {"pdf", "docx", "doc", "txt", "rtf", "odt", "md", "log"},
	"Spreadsheet": {"xlsx", "xls", "csv", "ods"},
	"Graphic":     {"svg", "psd", "ai", "eps", "dwg", "dxf"},
	"Code":        {"py", "c", "cpp", "h", "cs", "java", "js", "ts", "json", "xml", "sql", "sh", "bat", "ps1", "m", "go", "yaml", "yml"},
	"Compressed":  {"zip", "rar", "7z", "tar", "gz", "tgz", "bz2", "xz"},
	"Executable":  {"exe", "bin", "msi", "dll", "iso"},
}

// DocTypeMap returns ext -> document type (editable via settings API).
func (a *App) DocTypeMap() map[string]string {
	out := map[string]string{}
	for t, exts := range defaultTypeMap {
		for _, e := range exts {
			out[e] = t
		}
	}
	if raw := a.DB.GetMeta("doctype_map"); raw != "" {
		var over map[string]string
		if json.Unmarshal([]byte(raw), &over) == nil {
			for k, v := range over {
				out[strings.ToLower(strings.TrimPrefix(k, "."))] = v
			}
		}
	}
	return out
}

func (a *App) SetDocTypeMap(over map[string]string) error {
	for k, v := range over {
		if k == "" || v == "" || strings.ContainsAny(v, `/\:*?"<>|`) {
			return fmt.Errorf("bad mapping %q -> %q", k, v)
		}
	}
	b, _ := json.Marshal(over)
	a.DB.SetMeta("doctype_map", string(b))
	return nil
}

func (a *App) DocType(name string) (ext, dt string) {
	ext = strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
	if t, ok := a.DocTypeMap()[ext]; ok {
		return ext, t
	}
	return ext, "Other"
}

var badChars = regexp.MustCompile(`[<>:"/\\|?*\x00-\x1f]`)
var reserved = map[string]bool{"CON": true, "PRN": true, "AUX": true, "NUL": true, "COM1": true, "COM2": true, "COM3": true, "COM4": true, "COM5": true, "COM6": true, "COM7": true, "COM8": true, "COM9": true, "LPT1": true, "LPT2": true, "LPT3": true, "LPT4": true, "LPT5": true, "LPT6": true, "LPT7": true, "LPT8": true, "LPT9": true}

// SafeName makes a path segment valid on NTFS and ext4 while keeping it readable.
func SafeName(s string) string {
	s = badChars.ReplaceAllString(strings.TrimSpace(s), "_")
	s = strings.TrimRight(s, ". ")
	if s == "" || s == "." || s == ".." {
		s = "_"
	}
	base := strings.ToUpper(strings.TrimSuffix(s, filepath.Ext(s)))
	if reserved[base] {
		s = "_" + s
	}
	if len(s) > 200 {
		ext := filepath.Ext(s)
		if len(ext) > 20 {
			ext = ""
		}
		s = s[:200-len(ext)] + ext
	}
	return s
}

// RenderTemplate expands a folder template. Tokens: project doctype ext yyyy mm dd device tag:<name> meta:<field>.
func RenderTemplate(pattern string, vals map[string]string, tags []string, meta map[string]string) string {
	var segs []string
	for _, seg := range strings.Split(strings.ReplaceAll(pattern, "\\", "/"), "/") {
		out := seg
		for _, m := range tokenRe.FindAllStringSubmatch(seg, -1) {
			tok := m[1]
			var v string
			switch {
			case strings.HasPrefix(tok, "tag:"):
				pre := strings.TrimPrefix(tok, "tag:") + ":"
				for _, t := range tags {
					if strings.HasPrefix(strings.ToLower(t), strings.ToLower(pre)) {
						v = t[len(pre):]
						break
					}
				}
			case strings.HasPrefix(tok, "meta:"):
				v = meta[strings.TrimPrefix(tok, "meta:")]
			default:
				v = vals[tok]
			}
			out = strings.Replace(out, m[0], v, 1)
		}
		out = strings.TrimSpace(out)
		if out == "" || out == "-" || out == "--" {
			continue
		}
		segs = append(segs, SafeName(out))
	}
	return strings.Join(segs, "/")
}

var tokenRe = regexp.MustCompile(`\{([a-zA-Z0-9_:\-\. ]+)\}`)

// ---------------------------------------------------------------- templates & policies

type Template struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Pattern string `json:"pattern"`
	Default bool   `json:"is_default"`
}

func (a *App) ListTemplates() []Template {
	rows, _ := a.DB.Query(`SELECT id,name,pattern,is_default FROM templates ORDER BY name`)
	var out []Template
	if rows == nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var t Template
		var d int
		rows.Scan(&t.ID, &t.Name, &t.Pattern, &d)
		t.Default = d == 1
		out = append(out, t)
	}
	return out
}

func (a *App) templatePattern(name string) string {
	if name != "" {
		var p string
		if a.DB.QueryRow(`SELECT pattern FROM templates WHERE name=?`, name).Scan(&p) == nil {
			return p
		}
	}
	var p string
	if a.DB.QueryRow(`SELECT pattern FROM templates WHERE is_default=1 LIMIT 1`).Scan(&p) == nil {
		return p
	}
	return a.DB.Setting("folder_template")
}

type Policy struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Priority int    `json:"priority"`
	Project  string `json:"project"`
	DocType  string `json:"doctype"`
	Tag      string `json:"tag"`
	Ext      string `json:"ext"`
	Endpoint string `json:"endpoint"`
	Profile  string `json:"profile"`
	Encrypt  bool   `json:"encrypt"`
	Template string `json:"template"`
	Enabled  bool   `json:"enabled"`
}

func (a *App) ListPolicies() []Policy {
	rows, _ := a.DB.Query(`SELECT id,name,priority,project,doctype,tag,ext,endpoint,profile,encrypt,template,enabled FROM policies ORDER BY priority, id`)
	var out []Policy
	if rows == nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var p Policy
		var e, en int
		rows.Scan(&p.ID, &p.Name, &p.Priority, &p.Project, &p.DocType, &p.Tag, &p.Ext, &p.Endpoint, &p.Profile, &e, &p.Template, &en)
		p.Encrypt, p.Enabled = e == 1, en == 1
		out = append(out, p)
	}
	return out
}

func (a *App) SavePolicy(p Policy) (int64, error) {
	if p.Profile != "P0" && p.Profile != "P1" && p.Profile != "P2" {
		return 0, fmt.Errorf("profile must be P1 (1:1), P2 (1:2) or P0")
	}
	if p.Profile == "P0" && !a.DB.SettingBool("allow_p0") {
		return 0, fmt.Errorf("profile P0 (no protection) is disabled; an admin must enable allow_p0 first")
	}
	if p.Name == "" {
		return 0, fmt.Errorf("name required")
	}
	if p.Priority == 0 {
		p.Priority = 100
	}
	if p.ID > 0 {
		_, err := a.DB.Exec(`UPDATE policies SET name=?,priority=?,project=?,doctype=?,tag=?,ext=?,endpoint=?,profile=?,encrypt=?,template=?,enabled=? WHERE id=?`,
			p.Name, p.Priority, p.Project, p.DocType, p.Tag, strings.ToLower(p.Ext), p.Endpoint, p.Profile, b2i(p.Encrypt), p.Template, b2i(p.Enabled), p.ID)
		return p.ID, err
	}
	res, err := a.DB.Exec(`INSERT INTO policies(name,priority,project,doctype,tag,ext,endpoint,profile,encrypt,template,enabled) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		p.Name, p.Priority, p.Project, p.DocType, p.Tag, strings.ToLower(p.Ext), p.Endpoint, p.Profile, b2i(p.Encrypt), p.Template, b2i(p.Enabled))
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// Resolve returns the profile, encryption flag and template for a file about to be stored.
func (a *App) Resolve(project, doctype, ext, endpoint string, tags []string) (profile string, encrypt bool, template string, policy string) {
	profile = a.DB.Setting("default_profile")
	m := a.DB.Setting("encryption_mode")
	encrypt = m == "M2" || m == "M1+M2"
	pols := a.ListPolicies()
	sort.SliceStable(pols, func(i, j int) bool { return pols[i].Priority < pols[j].Priority })
	for _, p := range pols {
		if !p.Enabled {
			continue
		}
		if p.Project != "" && !strings.EqualFold(p.Project, project) {
			continue
		}
		if p.DocType != "" && !strings.EqualFold(p.DocType, doctype) {
			continue
		}
		if p.Ext != "" && p.Ext != ext {
			continue
		}
		if p.Endpoint != "" && p.Endpoint != endpoint {
			continue
		}
		if p.Tag != "" {
			ok := false
			for _, t := range tags {
				if strings.EqualFold(t, p.Tag) {
					ok = true
				}
			}
			if !ok {
				continue
			}
		}
		return p.Profile, p.Encrypt || encrypt, p.Template, p.Name
	}
	return
}

func today() string { return time.Now().Format("2006-01-02") }

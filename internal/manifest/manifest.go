package manifest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// Meta is the small subset of a manifest that scoop-sp displays.
type Meta struct {
	Name          string
	Bucket        string
	Path          string
	Version       string
	Description   string
	Homepage      string
	HasCheckver   bool
	HasAutoupdate bool
}

func stripBOM(data []byte) []byte {
	return bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
}

// ReadMeta parses display metadata from a manifest file. It decodes only the
// fields Scoop's UI needs instead of the whole manifest into a map, which is
// significantly faster when scanning thousands of manifests.
func ReadMeta(path string) (Meta, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Meta{}, err
	}
	meta, err := ParseMeta(data)
	if err != nil {
		return Meta{}, fmt.Errorf("解析 %s 失败: %w", path, err)
	}
	meta.Path = path
	return meta, nil
}

// ParseMeta parses display metadata from manifest bytes.
func ParseMeta(data []byte) (Meta, error) {
	data = stripBOM(data)
	var raw struct {
		Version     string          `json:"version"`
		Description string          `json:"description"`
		Homepage    string          `json:"homepage"`
		Checkver    json.RawMessage `json:"checkver"`
		Autoupdate  json.RawMessage `json:"autoupdate"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return Meta{}, err
	}
	return Meta{
		Version:       raw.Version,
		Description:   raw.Description,
		Homepage:      raw.Homepage,
		HasCheckver:   len(raw.Checkver) > 0,
		HasAutoupdate: len(raw.Autoupdate) > 0,
	}, nil
}

func nonEmptyString(v any) (string, bool) {
	s, ok := v.(string)
	if !ok {
		return "", false
	}
	s = strings.TrimSpace(s)
	return s, s != ""
}

func hasHash(v any) bool {
	switch h := v.(type) {
	case string:
		return strings.TrimSpace(h) != ""
	case map[string]any:
		// hash extraction object, e.g. {"url": "...", "regex": "..."}
		_, ok := h["url"]
		return ok
	}
	return false
}

// Validate performs structural checks on a manifest without network access.
// It returns blocking errors and non-blocking warnings.
func Validate(data []byte) (errs []string, warns []string) {
	var raw any
	if err := json.Unmarshal(data, &raw); err != nil {
		return []string{"JSON 解析失败: " + err.Error()}, nil
	}
	obj, ok := raw.(map[string]any)
	if !ok {
		return []string{"清单必须是 JSON 对象"}, nil
	}

	for _, key := range []string{"version", "description", "homepage"} {
		if _, ok := nonEmptyString(obj[key]); !ok {
			errs = append(errs, fmt.Sprintf("缺少或为空的字段: %s", key))
		}
	}
	switch lic := obj["license"].(type) {
	case string:
		if strings.TrimSpace(lic) == "" {
			errs = append(errs, "缺少或为空的字段: license")
		}
	case map[string]any:
		if _, ok := nonEmptyString(lic["identifier"]); !ok {
			if _, ok := nonEmptyString(lic["url"]); !ok {
				errs = append(errs, "license 对象缺少 identifier 或 url")
			}
		}
	default:
		errs = append(errs, "缺少或为空的字段: license")
	}

	if arch, ok := obj["architecture"].(map[string]any); ok {
		if len(arch) == 0 {
			errs = append(errs, "architecture 为空")
		}
		archNames := make([]string, 0, len(arch))
		for name := range arch {
			archNames = append(archNames, name)
		}
		slices.Sort(archNames)
		for _, name := range archNames {
			am, ok := arch[name].(map[string]any)
			if !ok {
				errs = append(errs, fmt.Sprintf("architecture.%s 必须是对象", name))
				continue
			}
			if _, ok := nonEmptyString(am["url"]); !ok {
				errs = append(errs, fmt.Sprintf("architecture.%s 缺少 url", name))
			}
			if !hasHash(am["hash"]) {
				errs = append(errs, fmt.Sprintf("architecture.%s 缺少 hash", name))
			}
		}
	} else {
		if _, ok := nonEmptyString(obj["url"]); !ok {
			errs = append(errs, "缺少 url（或 architecture.url）")
		}
		if !hasHash(obj["hash"]) {
			errs = append(errs, "缺少 hash（或 architecture.hash）")
		}
	}

	if _, ok := obj["checkver"]; !ok {
		warns = append(warns, "缺少 checkver，无法自动检查更新")
	}
	if _, ok := obj["autoupdate"]; !ok {
		warns = append(warns, "缺少 autoupdate，自动更新时无法更新下载地址与哈希")
	}
	return errs, warns
}

type compiledSchema struct {
	sch *jsonschema.Schema
	err string
}

// schemaCache memoizes compiled schemas by path so bulk validation does not
// re-read and recompile Scoop's schema for every manifest.
var schemaCache sync.Map

func loadSchema(schemaPath string) (*jsonschema.Schema, string) {
	if v, ok := schemaCache.Load(schemaPath); ok {
		cs := v.(compiledSchema)
		return cs.sch, cs.err
	}
	schemaData, err := os.ReadFile(schemaPath)
	if err != nil {
		return nil, ""
	}
	compiler := jsonschema.NewCompiler()
	schemaDoc, err := jsonschema.UnmarshalJSON(bytes.NewReader(schemaData))
	if err != nil {
		cs := compiledSchema{err: "加载 schema 失败: " + err.Error()}
		schemaCache.Store(schemaPath, cs)
		return nil, cs.err
	}
	if err := compiler.AddResource("scoop-schema.json", schemaDoc); err != nil {
		cs := compiledSchema{err: "加载 schema 失败: " + err.Error()}
		schemaCache.Store(schemaPath, cs)
		return nil, cs.err
	}
	sch, err := compiler.Compile("scoop-schema.json")
	if err != nil {
		cs := compiledSchema{err: "编译 schema 失败: " + err.Error()}
		schemaCache.Store(schemaPath, cs)
		return nil, cs.err
	}
	schemaCache.Store(schemaPath, compiledSchema{sch: sch})
	return sch, ""
}

// SchemaValidate validates a manifest against Scoop's schema.json when available.
// The bool result reports whether schema validation actually ran.
func SchemaValidate(data []byte, schemaPath string) (bool, []string) {
	if schemaPath == "" {
		return false, nil
	}
	sch, schemaErr := loadSchema(schemaPath)
	if sch == nil {
		if schemaErr == "" {
			return false, nil
		}
		return true, []string{schemaErr}
	}
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
	if err != nil {
		return true, []string{"JSON 解析失败: " + err.Error()}
	}
	if err := sch.Validate(inst); err != nil {
		return true, []string{"schema 校验失败: " + err.Error()}
	}
	return true, nil
}

const (
	ReadmeStart = "<!-- apps:start -->"
	ReadmeEnd   = "<!-- apps:end -->"
)

// SyncReadme regenerates the app table between the markers in README.md.
// It reports whether the file changed.
func SyncReadme(readmePath, bucketDir string) (bool, error) {
	data, err := os.ReadFile(readmePath)
	if err != nil {
		return false, err
	}
	text := string(data)
	i := strings.Index(text, ReadmeStart)
	j := strings.Index(text, ReadmeEnd)
	if i < 0 || j < 0 || j < i {
		return false, fmt.Errorf("README 缺少 %s / %s 标记", ReadmeStart, ReadmeEnd)
	}

	entries, err := os.ReadDir(bucketDir)
	if err != nil {
		return false, err
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		names = append(names, strings.TrimSuffix(e.Name(), ".json"))
	}
	slices.Sort(names)

	var sb strings.Builder
	sb.WriteString(ReadmeStart + "\n\n| 软件 | 版本 | 说明 |\n| --- | --- | --- |\n")
	for _, n := range names {
		meta, err := ReadMeta(filepath.Join(bucketDir, n+".json"))
		if err != nil {
			return false, err
		}
		desc := strings.ReplaceAll(meta.Description, "|", "\\|")
		desc = strings.ReplaceAll(desc, "\r", " ")
		desc = strings.ReplaceAll(desc, "\n", " ")
		fmt.Fprintf(&sb, "| [%s](bucket/%s.json) | %s | %s |\n", n, n, meta.Version, desc)
	}
	sb.WriteString("\n" + ReadmeEnd)

	newText := text[:i] + sb.String() + text[j+len(ReadmeEnd):]
	if newText == text {
		return false, nil
	}
	return true, os.WriteFile(readmePath, []byte(newText), 0o644)
}

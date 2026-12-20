package manifest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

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

// ReadMeta parses display metadata from a manifest file.
func ReadMeta(path string) (Meta, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Meta{}, err
	}
	var obj map[string]any
	if err := json.Unmarshal(data, &obj); err != nil {
		return Meta{}, fmt.Errorf("解析 %s 失败: %w", path, err)
	}
	str := func(k string) string {
		if v, ok := obj[k].(string); ok {
			return v
		}
		return ""
	}
	m := Meta{
		Path:        path,
		Version:     str("version"),
		Description: str("description"),
		Homepage:    str("homepage"),
	}
	_, m.HasCheckver = obj["checkver"]
	_, m.HasAutoupdate = obj["autoupdate"]
	return m, nil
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
		sort.Strings(archNames)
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

// SchemaValidate validates a manifest against Scoop's schema.json when available.
// The bool result reports whether schema validation actually ran.
func SchemaValidate(data []byte, schemaPath string) (bool, []string) {
	if schemaPath == "" {
		return false, nil
	}
	schemaData, err := os.ReadFile(schemaPath)
	if err != nil {
		return false, nil
	}
	compiler := jsonschema.NewCompiler()
	schemaDoc, err := jsonschema.UnmarshalJSON(bytes.NewReader(schemaData))
	if err != nil {
		return false, []string{"加载 schema 失败: " + err.Error()}
	}
	if err := compiler.AddResource("scoop-schema.json", schemaDoc); err != nil {
		return true, []string{"加载 schema 失败: " + err.Error()}
	}
	sch, err := compiler.Compile("scoop-schema.json")
	if err != nil {
		return true, []string{"编译 schema 失败: " + err.Error()}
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
	sort.Strings(names)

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

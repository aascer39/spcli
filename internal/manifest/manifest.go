package manifest

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"
	textunicode "golang.org/x/text/encoding/unicode"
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

// JSONText converts BOM-marked UTF-16 manifests to UTF-8 and removes an
// optional UTF-8 BOM. Plain UTF-8 keeps its original backing bytes.
func JSONText(data []byte) []byte {
	if len(data) >= 2 && len(data)%2 == 0 &&
		((data[0] == 0xff && data[1] == 0xfe) || (data[0] == 0xfe && data[1] == 0xff)) {
		decoder := textunicode.UTF16(textunicode.LittleEndian, textunicode.ExpectBOM).NewDecoder()
		if decoded, err := decoder.Bytes(data); err == nil {
			return decoded
		}
	}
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

type rawMeta struct {
	Version     string           `json:"version"`
	Description string           `json:"description"`
	Homepage    string           `json:"homepage"`
	Checkver    jsonFieldPresent `json:"checkver"`
	Autoupdate  jsonFieldPresent `json:"autoupdate"`
}

type jsonFieldPresent bool

func (p *jsonFieldPresent) UnmarshalJSON([]byte) error {
	*p = true
	return nil
}

// ParseMeta parses display metadata from manifest bytes.
func ParseMeta(data []byte) (Meta, error) {
	var raw rawMeta
	if err := json.Unmarshal(JSONText(data), &raw); err != nil {
		return Meta{}, err
	}
	return raw.meta(), nil
}

func (raw rawMeta) meta() Meta {
	return Meta{
		Version:       raw.Version,
		Description:   raw.Description,
		Homepage:      raw.Homepage,
		HasCheckver:   bool(raw.Checkver),
		HasAutoupdate: bool(raw.Autoupdate),
	}
}

// ListMeta reads direct bucket manifests in app-name order. Unreadable and
// invalid files are omitted; a directory read error is returned to callers.
func ListMeta(dir string) ([]Meta, error) {
	return listMeta(dir, false)
}

func listMeta(dir string, strict bool) ([]Meta, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	type manifestFile struct {
		filename string
		name     string
	}
	var files []manifestFile
	for _, entry := range entries {
		base := entry.Name()
		ext := filepath.Ext(base)
		if !entry.IsDir() && strings.EqualFold(ext, ".json") {
			files = append(files, manifestFile{filename: base, name: strings.TrimSuffix(base, ext)})
		}
	}
	slices.SortStableFunc(files, func(a, b manifestFile) int { return strings.Compare(a.name, b.name) })
	metas := make([]Meta, len(files))
	var errorsByFile []error
	if strict {
		errorsByFile = make([]error, len(files))
	}
	runFileWorkers(len(files), func(i int) {
		file := files[i]
		m, err := ReadMeta(filepath.Join(dir, file.filename))
		if err == nil {
			m.Name = file.name
			metas[i] = m
		} else if strict {
			errorsByFile[i] = err
		}
	})
	for _, err := range errorsByFile {
		if err != nil {
			return nil, err
		}
	}
	return slices.DeleteFunc(metas, func(m Meta) bool { return m.Path == "" }), nil
}

func runFileWorkers(count int, work func(int)) {
	workers := min(count, runtime.GOMAXPROCS(0), 8)
	if workers <= 1 {
		for i := range count {
			work(i)
		}
		return
	}
	var wg sync.WaitGroup
	for worker := range workers {
		wg.Go(func() {
			for i := worker; i < count; i += workers {
				work(i)
			}
		})
	}
	wg.Wait()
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
	if err := json.Unmarshal(JSONText(data), &raw); err != nil {
		return []string{"JSON 解析失败: " + err.Error()}, nil
	}
	return validateStructure(raw)
}

func validateStructure(raw any) (errs, warns []string) {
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

func loadSchema(schemaPath string) compiledSchema {
	if schemaPath == "" {
		return compiledSchema{}
	}
	schemaData, err := os.ReadFile(schemaPath)
	if err != nil {
		return compiledSchema{}
	}
	compiler := jsonschema.NewCompiler()
	schemaDoc, err := jsonschema.UnmarshalJSON(bytes.NewReader(JSONText(schemaData)))
	if err != nil {
		return compiledSchema{err: "加载 schema 失败: " + err.Error()}
	}
	if err := compiler.AddResource("scoop-schema.json", schemaDoc); err != nil {
		return compiledSchema{err: "加载 schema 失败: " + err.Error()}
	}
	sch, err := compiler.Compile("scoop-schema.json")
	if err != nil {
		return compiledSchema{err: "编译 schema 失败: " + err.Error()}
	}
	return compiledSchema{sch: sch}
}

// ValidateWithSchema checks the manifest structure and, when available, the
// Scoop schema. Both checks use the same decoded JSON with exact numbers.
func ValidateWithSchema(data []byte, findSchema func() string) (errs, warns []string) {
	return NewValidator(findSchema)(data)
}

// NewValidator lazily compiles the schema once for a batch. Subsequent
// batches load a fresh schema even when the file path stays the same.
func NewValidator(findSchema func() string) func([]byte) ([]string, []string) {
	schema := sync.OnceValue(func() compiledSchema { return loadSchema(findSchema()) })
	return func(data []byte) (errs, warns []string) {
		instance, err := jsonschema.UnmarshalJSON(bytes.NewReader(JSONText(data)))
		if err != nil {
			return []string{"JSON 解析失败: " + err.Error()}, nil
		}
		errs, warns = validateStructure(instance)
		if len(errs) == 0 {
			errs = schema().validate(instance)
		}
		return errs, warns
	}
}

// FileValidation holds the read failure or validation diagnostics for one path.
type FileValidation struct {
	ReadError error
	Errors    []string
	Warnings  []string
}

// ValidateFiles checks manifests concurrently using one schema per batch.
// Results have the same order as paths.
func ValidateFiles(paths []string, findSchema func() string) []FileValidation {
	validate := NewValidator(findSchema)
	results := make([]FileValidation, len(paths))
	runFileWorkers(len(paths), func(i int) {
		data, err := readValidationFile(paths[i])
		if err != nil {
			results[i].ReadError = err
			return
		}
		results[i].Errors, results[i].Warnings = validate(data)
	})
	return results
}

// Prefer a direct read so normal lookups need no directory scan. A manifest
// listed on a case-sensitive filesystem may have an uppercase extension.
func readValidationFile(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if !errors.Is(err, fs.ErrNotExist) {
		return data, err
	}
	dir, wanted := filepath.Dir(path), filepath.Base(path)
	entries, dirErr := os.ReadDir(dir)
	if dirErr != nil {
		return nil, err
	}
	var match string
	for _, entry := range entries {
		if entry.IsDir() || !strings.EqualFold(entry.Name(), wanted) {
			continue
		}
		if match != "" {
			return nil, fmt.Errorf("多个清单与 %s 匹配", path)
		}
		match = entry.Name()
	}
	if match == "" {
		return nil, err
	}
	return os.ReadFile(filepath.Join(dir, match))
}

func (schema compiledSchema) validate(instance any) []string {
	if schema.sch == nil {
		if schema.err == "" {
			return nil
		}
		return []string{schema.err}
	}
	if err := schema.sch.Validate(instance); err != nil {
		return []string{"schema 校验失败: " + err.Error()}
	}
	return nil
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

	metas, err := listMeta(bucketDir, true)
	if err != nil {
		return false, err
	}

	var sb strings.Builder
	sb.WriteString(ReadmeStart + "\n\n| 软件 | 版本 | 说明 |\n| --- | --- | --- |\n")
	for _, meta := range metas {
		desc := strings.ReplaceAll(meta.Description, "|", "\\|")
		desc = strings.ReplaceAll(desc, "\r", " ")
		desc = strings.ReplaceAll(desc, "\n", " ")
		fmt.Fprintf(&sb, "| [%s](bucket/%s) | %s | %s |\n", meta.Name, filepath.Base(meta.Path), meta.Version, desc)
	}
	sb.WriteString("\n" + ReadmeEnd)

	newText := text[:i] + sb.String() + text[j+len(ReadmeEnd):]
	if newText == text {
		return false, nil
	}
	return true, os.WriteFile(readmePath, []byte(newText), 0o644)
}

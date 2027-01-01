package upstream

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"math/big"
	"slices"
	"strings"
)

// isGeneratedField recognizes concrete version, URL and hash fields that
// checkver updates. The autoupdate templates are user-editable rules.
func isGeneratedField(parent, key string) bool {
	if parent == "" {
		return key == "version" || key == "url" || key == "hash"
	}
	architecture, ok := strings.CutPrefix(parent, "architecture.")
	return ok && architecture != "" && !strings.Contains(architecture, ".") &&
		(key == "url" || key == "hash")
}

func parseObject(data []byte, label string) (map[string]any, error) {
	var obj map[string]any
	data = bytes.Trim(data, " \t\r\n")
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := decoder.Decode(&obj); err != nil {
		return nil, fmt.Errorf("%s不是合法 JSON 对象: %w", label, err)
	}
	if decoder.InputOffset() != int64(len(data)) {
		return nil, fmt.Errorf("%s不是合法 JSON 对象: JSON 对象后有额外内容", label)
	}
	if obj == nil {
		return nil, fmt.Errorf("%s必须是 JSON 对象", label)
	}
	return obj, nil
}

func joinPath(prefix, key string) string {
	if prefix == "" {
		return key
	}
	return prefix + "." + key
}

func compareIgnoringGenerated(a, b any, prefix string) bool {
	am, aok := a.(map[string]any)
	bm, bok := b.(map[string]any)
	if aok && bok {
		for k, av := range am {
			if isGeneratedField(prefix, k) {
				continue
			}
			bv, exists := bm[k]
			if !exists || !compareIgnoringGenerated(av, bv, joinPath(prefix, k)) {
				return false
			}
		}
		for k := range bm {
			if isGeneratedField(prefix, k) {
				continue
			}
			if _, exists := am[k]; !exists {
				return false
			}
		}
		return true
	}
	return equalJSON(a, b)
}

func equalJSON(a, b any) bool {
	switch av := a.(type) {
	case json.Number:
		bv, ok := b.(json.Number)
		return ok && equalJSONNumber(av, bv)
	case map[string]any:
		bv, ok := b.(map[string]any)
		return ok && maps.EqualFunc(av, bv, equalJSON)
	case []any:
		bv, ok := b.([]any)
		return ok && slices.EqualFunc(av, bv, equalJSON)
	default:
		return a == b
	}
}

func equalJSONNumber(a, b json.Number) bool {
	if a == b {
		return true
	}
	aDigits, aExponent, aOffset := decimalParts(a.String())
	bDigits, bExponent, bOffset := decimalParts(b.String())
	if aDigits != bDigits {
		return false
	}
	if aDigits == "" {
		return true // All spellings of zero compare equal.
	}
	if aExponent == bExponent {
		return aOffset == bOffset
	}
	// Compare signed decimal exponents without expanding powers of ten.
	var left, right, shift big.Int
	left.SetString(aExponent, 10)
	right.SetString(bExponent, 10)
	left.Add(&left, shift.SetInt64(aOffset))
	right.Add(&right, shift.SetInt64(bOffset))
	return left.Cmp(&right) == 0
}

// decimalParts normalizes the coefficient of a validated JSON number. The
// offset adjusts the explicit exponent for the decimal point and zeroes.
func decimalParts(s string) (digits, exponent string, offset int64) {
	exponent = "0"
	if i := strings.IndexAny(s, "eE"); i >= 0 {
		s, exponent = s[:i], s[i+1:]
	}
	s, negative := strings.CutPrefix(s, "-")
	whole, fraction, hasPoint := strings.Cut(s, ".")
	if hasPoint {
		s = whole + fraction
	}
	s = strings.TrimLeft(s, "0")
	digits = strings.TrimRight(s, "0")
	offset = int64(len(s) - len(digits) - len(fraction))
	if negative && digits != "" {
		digits = "-" + digits
	}
	return digits, exponent, offset
}

// HasScriptChanges reports whether incoming changes installation logic or any
// other non-version field relative to baseline. Concrete version/url/hash
// fields are ignored while autoupdate templates remain part of the script.
func HasScriptChanges(baseline, incoming []byte) (bool, error) {
	plan, err := PrepareScriptMerge(baseline, incoming)
	if err != nil {
		return false, err
	}
	return plan.Changed(), nil
}

// ScriptMergePlan keeps the decoded upstream manifests for a version-agnostic
// change check followed by a script-only merge.
type ScriptMergePlan struct {
	baseline map[string]any
	incoming map[string]any
}

// PrepareScriptMerge decodes the baseline and incoming manifests once.
func PrepareScriptMerge(baseline, incoming []byte) (ScriptMergePlan, error) {
	base, err := parseObject(baseline, "baseline ")
	if err != nil {
		return ScriptMergePlan{}, err
	}
	next, err := parseObject(incoming, "上游清单")
	if err != nil {
		return ScriptMergePlan{}, err
	}
	return ScriptMergePlan{baseline: base, incoming: next}, nil
}

func (p ScriptMergePlan) Changed() bool {
	return !compareIgnoringGenerated(p.baseline, p.incoming, "")
}

func (p ScriptMergePlan) Merge(local []byte, force bool) ([]byte, []string, error) {
	cur, err := parseObject(local, "本地清单")
	if err != nil {
		return nil, nil, err
	}
	return mergeParsed(p.baseline, cur, p.incoming, nil, MergeOptions{ScriptOnly: true, Force: force})
}

// HasCustomChanges reports whether local differs from the upstream baseline in
// fields other than generated version/url/hash values.
func HasCustomChanges(baseline, local []byte) (bool, error) {
	base, err := parseObject(baseline, "baseline ")
	if err != nil {
		return false, err
	}
	cur, err := parseObject(local, "本地清单")
	if err != nil {
		return false, err
	}
	return !compareIgnoringGenerated(base, cur, ""), nil
}

func samePresence(a any, aok bool, b any, bok bool) bool {
	if aok != bok {
		return false
	}
	if !aok {
		return true
	}
	return equalJSON(a, b)
}

func mergeMaps(prefix string, base, local, incoming map[string]any, conflicts *[]string, preserveGenerated bool) map[string]any {
	keys := make([]string, 0, max(len(base), len(local), len(incoming)))
	for k := range base {
		keys = append(keys, k)
	}
	for k := range local {
		if _, exists := base[k]; !exists {
			keys = append(keys, k)
		}
	}
	for k := range incoming {
		_, inBase := base[k]
		_, inLocal := local[k]
		if !inBase && !inLocal {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)

	out := make(map[string]any, len(keys))
	for _, k := range keys {
		bv, bok := base[k]
		lv, lok := local[k]
		iv, iok := incoming[k]

		// In script-only mode the local version/url/hash always win.
		if preserveGenerated && isGeneratedField(prefix, k) {
			if lok {
				out[k] = lv
			} else if iok {
				out[k] = iv
			}
			continue
		}

		switch {
		case samePresence(lv, lok, iv, iok):
			if lok {
				out[k] = lv
			}
		case samePresence(bv, bok, lv, lok):
			if iok {
				out[k] = iv
			}
		case samePresence(bv, bok, iv, iok):
			if lok {
				out[k] = lv
			}
		default:
			// Both sides changed the same key differently.
			lm, lmap := lv.(map[string]any)
			im, imap := iv.(map[string]any)
			if lok && iok && lmap && imap {
				bm, _ := bv.(map[string]any)
				if bm == nil {
					bm = map[string]any{}
				}
				out[k] = mergeMaps(joinPath(prefix, k), bm, lm, im, conflicts, preserveGenerated)
				continue
			}
			if isGeneratedField(prefix, k) {
				if iok {
					out[k] = iv
				}
				continue
			}
			*conflicts = append(*conflicts, joinPath(prefix, k))
			if iok {
				out[k] = iv
			}
		}
	}
	return out
}

// MergeOptions controls how an upstream manifest is merged.
type MergeOptions struct {
	// ScriptOnly preserves the local concrete version/url/hash fields and only
	// applies installation-script and other non-generated changes.
	ScriptOnly bool
	// Force discards local script customizations and conflicts. In script-only
	// mode concrete generated fields are still preserved from local.
	Force bool
}

func marshalMerged(obj map[string]any) ([]byte, error) {
	out, err := json.MarshalIndent(obj, "", "    ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}

// Restore generated values after map-level shortcuts have selected whole
// subtrees. When upstream removes an architecture, keep only its local
// download fields, allowing the old installation commands to be removed.
func preserveGeneratedFromLocal(local, merged map[string]any) {
	for _, key := range []string{"version", "url", "hash"} {
		if value, ok := local[key]; ok {
			merged[key] = value
		}
	}
	architectures, _ := local["architecture"].(map[string]any)
	var mergedArchitectures map[string]any
	for name, value := range architectures {
		arch, _ := value.(map[string]any)
		url, hasURL := arch["url"]
		hash, hasHash := arch["hash"]
		if !hasURL && !hasHash {
			continue
		}
		if mergedArchitectures == nil {
			mergedArchitectures = cloneManifestObject(merged, "architecture")
		}
		target := cloneManifestObject(mergedArchitectures, name)
		if hasURL {
			target["url"] = url
		}
		if hasHash {
			target["hash"] = hash
		}
	}
}

func cloneManifestObject(parent map[string]any, key string) map[string]any {
	existing, _ := parent[key].(map[string]any)
	var object map[string]any
	if existing == nil {
		object = make(map[string]any)
	} else {
		object = maps.Clone(existing)
	}
	parent[key] = object
	return object
}

// Merge combines the upstream baseline, the current local manifest and the new
// upstream manifest. If local only has generated-field changes, the new
// upstream bytes are returned unchanged. Otherwise local custom fields are
// preserved and conflicting non-generated fields are reported in conflicts.
func Merge(baseline, local, incoming []byte) (merged []byte, conflicts []string, err error) {
	return MergeWithOptions(baseline, local, incoming, MergeOptions{})
}

// MergeWithOptions combines manifests using the requested sync policy.
func MergeWithOptions(baseline, local, incoming []byte, opts MergeOptions) (merged []byte, conflicts []string, err error) {
	baseObj, err := parseObject(baseline, "baseline ")
	if err != nil {
		return nil, nil, err
	}
	localObj, err := parseObject(local, "本地清单")
	if err != nil {
		return nil, nil, err
	}
	incomingObj, err := parseObject(incoming, "上游清单")
	if err != nil {
		return nil, nil, err
	}
	return mergeParsed(baseObj, localObj, incomingObj, incoming, opts)
}

func mergeParsed(baseObj, localObj, incomingObj map[string]any, incoming []byte, opts MergeOptions) (merged []byte, conflicts []string, err error) {
	if opts.Force {
		if !opts.ScriptOnly {
			return append([]byte(nil), incoming...), nil, nil
		}
		mergedObj := maps.Clone(incomingObj)
		preserveGeneratedFromLocal(localObj, mergedObj)
		out, err := marshalMerged(mergedObj)
		return out, nil, err
	}
	if !opts.ScriptOnly && compareIgnoringGenerated(baseObj, localObj, "") {
		return append([]byte(nil), incoming...), nil, nil
	}
	mergedObj := mergeMaps("", baseObj, localObj, incomingObj, &conflicts, opts.ScriptOnly)
	if opts.ScriptOnly {
		preserveGeneratedFromLocal(localObj, mergedObj)
	}
	out, err := marshalMerged(mergedObj)
	if err != nil {
		return nil, conflicts, err
	}
	return out, conflicts, nil
}

// ShortHash returns the first n characters of a SHA256 hex digest.
func ShortHash(h string, n int) string {
	if n <= 0 || len(h) <= n {
		return h
	}
	return strings.TrimSpace(h[:n])
}

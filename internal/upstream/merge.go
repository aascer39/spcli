package upstream

import (
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"
)

// generatedKeys are fields normally rewritten by checkver -Update / Excavator.
// Differences in these fields alone are not treated as local customization.
func isGeneratedKey(key string) bool {
	switch key {
	case "version", "url", "hash":
		return true
	}
	return false
}

func parseObject(data []byte, label string) (map[string]any, error) {
	var obj map[string]any
	if err := json.Unmarshal(data, &obj); err != nil {
		return nil, fmt.Errorf("%s不是合法 JSON 对象: %w", label, err)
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

func compareIgnoringGenerated(a, b any) bool {
	am, aok := a.(map[string]any)
	bm, bok := b.(map[string]any)
	if aok && bok {
		for k, av := range am {
			if isGeneratedKey(k) {
				continue
			}
			bv, exists := bm[k]
			if !exists || !compareIgnoringGenerated(av, bv) {
				return false
			}
		}
		for k := range bm {
			if isGeneratedKey(k) {
				continue
			}
			if _, exists := am[k]; !exists {
				return false
			}
		}
		return true
	}
	return reflect.DeepEqual(a, b)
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
	return !compareIgnoringGenerated(base, cur), nil
}

func samePresence(a any, aok bool, b any, bok bool) bool {
	if aok != bok {
		return false
	}
	if !aok {
		return true
	}
	return reflect.DeepEqual(a, b)
}

func mergeMaps(prefix string, base, local, incoming map[string]any, conflicts *[]string) map[string]any {
	keys := map[string]struct{}{}
	for k := range base {
		keys[k] = struct{}{}
	}
	for k := range local {
		keys[k] = struct{}{}
	}
	for k := range incoming {
		keys[k] = struct{}{}
	}
	ordered := make([]string, 0, len(keys))
	for k := range keys {
		ordered = append(ordered, k)
	}
	sort.Strings(ordered)

	out := make(map[string]any, len(ordered))
	for _, k := range ordered {
		path := joinPath(prefix, k)
		bv, bok := base[k]
		lv, lok := local[k]
		iv, iok := incoming[k]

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
				out[k] = mergeMaps(path, bm, lm, im, conflicts)
				continue
			}
			if isGeneratedKey(k) {
				if iok {
					out[k] = iv
				}
				continue
			}
			*conflicts = append(*conflicts, path)
			if iok {
				out[k] = iv
			}
		}
	}
	return out
}

// Merge combines the upstream baseline, the current local manifest and the new
// upstream manifest. If local only has generated-field changes, the new
// upstream bytes are returned unchanged. Otherwise local custom fields are
// preserved and conflicting non-generated fields are reported in conflicts.
func Merge(baseline, local, incoming []byte) (merged []byte, conflicts []string, err error) {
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
	if compareIgnoringGenerated(baseObj, localObj) {
		return append([]byte(nil), incoming...), nil, nil
	}
	mergedObj := mergeMaps("", baseObj, localObj, incomingObj, &conflicts)
	out, err := json.MarshalIndent(mergedObj, "", "    ")
	if err != nil {
		return nil, conflicts, err
	}
	out = append(out, '\n')
	return out, conflicts, nil
}

// ShortHash returns the first n characters of a SHA256 hex digest.
func ShortHash(h string, n int) string {
	if n <= 0 || len(h) <= n {
		return h
	}
	return strings.TrimSpace(h[:n])
}

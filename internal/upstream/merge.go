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

// isPreservedGeneratedPath reports whether path points to a concrete generated
// field that script-only sync keeps from the local manifest. Templates under
// autoupdate are installation logic and are intentionally not preserved.
func isPreservedGeneratedPath(path string) bool {
	if path == "version" || path == "url" || path == "hash" {
		return true
	}
	parts := strings.Split(path, ".")
	if len(parts) >= 2 && parts[0] == "architecture" {
		last := parts[len(parts)-1]
		return last == "url" || last == "hash"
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
	return compareIgnoringPath(a, b, "", func(_ string) bool { return false }, true)
}

func compareIgnoringPath(a, b any, prefix string, skip func(string) bool, skipGeneratedKeys bool) bool {
	am, aok := a.(map[string]any)
	bm, bok := b.(map[string]any)
	if aok && bok {
		for k, av := range am {
			if skipGeneratedKeys && isGeneratedKey(k) {
				continue
			}
			path := joinPath(prefix, k)
			if skip(path) {
				continue
			}
			bv, exists := bm[k]
			if !exists || !compareIgnoringPath(av, bv, path, skip, skipGeneratedKeys) {
				return false
			}
		}
		for k := range bm {
			if skipGeneratedKeys && isGeneratedKey(k) {
				continue
			}
			path := joinPath(prefix, k)
			if skip(path) {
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

// HasScriptChanges reports whether incoming changes installation logic or any
// other non-version field relative to baseline. Concrete version/url/hash
// fields are ignored while autoupdate templates remain part of the script.
func HasScriptChanges(baseline, incoming []byte) (bool, error) {
	base, err := parseObject(baseline, "baseline ")
	if err != nil {
		return false, err
	}
	next, err := parseObject(incoming, "上游清单")
	if err != nil {
		return false, err
	}
	return !compareIgnoringPath(base, next, "", isPreservedGeneratedPath, false), nil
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

func mergeMaps(prefix string, base, local, incoming map[string]any, conflicts *[]string, preserveGenerated bool) map[string]any {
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

		// In script-only mode the local version/url/hash always win.
		if preserveGenerated && isPreservedGeneratedPath(path) {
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
				out[k] = mergeMaps(path, bm, lm, im, conflicts, preserveGenerated)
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

func preserveGeneratedFromLocal(prefix string, local, incoming map[string]any) {
	for k, lv := range local {
		path := joinPath(prefix, k)
		if isPreservedGeneratedPath(path) {
			incoming[k] = lv
			continue
		}
		lm, lok := lv.(map[string]any)
		im, iok := incoming[k].(map[string]any)
		if lok && iok {
			preserveGeneratedFromLocal(path, lm, im)
		}
	}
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
	if opts.Force {
		if !opts.ScriptOnly {
			return append([]byte(nil), incoming...), nil, nil
		}
		preserveGeneratedFromLocal("", localObj, incomingObj)
		out, err := marshalMerged(incomingObj)
		return out, nil, err
	}
	if !opts.ScriptOnly && compareIgnoringGenerated(baseObj, localObj) {
		return append([]byte(nil), incoming...), nil, nil
	}
	mergedObj := mergeMaps("", baseObj, localObj, incomingObj, &conflicts, opts.ScriptOnly)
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

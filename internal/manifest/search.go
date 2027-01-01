package manifest

import (
	"bytes"
	"encoding/json"
	"strings"
)

type searchCommands struct {
	Bin       json.RawMessage `json:"bin"`
	Shortcuts json.RawMessage `json:"shortcuts"`
}

// MatchSearchMeta decodes display metadata and command fields in one pass.
// needle is a lowercased literal. The architecture resolver is called only
// when the manifest contains architecture overrides.
func MatchSearchMeta(data []byte, needle string, architecture func() string) (Meta, bool) {
	var raw struct {
		rawMeta
		searchCommands
		Architecture json.RawMessage `json:"architecture"`
	}
	if json.Unmarshal(JSONText(data), &raw) != nil {
		return Meta{}, false
	}
	if strings.Contains(strings.ToLower(raw.Description), needle) {
		return raw.meta(), true
	}
	commands := raw.searchCommands
	if len(raw.Architecture) != 0 {
		selected := architectureCommands(raw.Architecture, architecture())
		if nonEmptySearchField(selected.Bin) {
			commands.Bin = selected.Bin
		}
		if nonEmptySearchField(selected.Shortcuts) {
			commands.Shortcuts = selected.Shortcuts
		}
	}
	return raw.meta(), commands.matches(needle)
}

func architectureCommands(data json.RawMessage, architecture string) searchCommands {
	// Only copy the selected variant. Keep it raw until selection is complete
	// so duplicate architecture keys replace the whole variant.
	var commands json.RawMessage
	switch architecture {
	case "32bit":
		var variant struct {
			Commands json.RawMessage `json:"32bit"`
		}
		_ = json.Unmarshal(data, &variant)
		commands = variant.Commands
	case "64bit":
		var variant struct {
			Commands json.RawMessage `json:"64bit"`
		}
		_ = json.Unmarshal(data, &variant)
		commands = variant.Commands
	case "arm64":
		var variant struct {
			Commands json.RawMessage `json:"arm64"`
		}
		_ = json.Unmarshal(data, &variant)
		commands = variant.Commands
	}
	var selected searchCommands
	if len(commands) != 0 {
		_ = json.Unmarshal(commands, &selected)
	}
	return selected
}

func nonEmptySearchField(raw json.RawMessage) bool {
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) || bytes.Equal(raw, []byte(`""`)) {
		return false
	}
	return raw[0] != '[' || len(bytes.TrimSpace(raw[1:len(raw)-1])) > 0
}

// Scoop accepts a single binary, a list of binaries and tuples holding an
// executable, its alias, and optional arguments. Shortcut tuples have a display
// name in their second field. Arguments and icons are not search terms.
func (fields searchCommands) matches(needle string) bool {
	match := func(value string) bool {
		return strings.Contains(strings.ToLower(value), needle)
	}
	matchExecutable := func(value string) bool {
		if i := strings.LastIndexAny(value, `/\`); i >= 0 {
			value = value[i+1:]
		}
		return match(value)
	}
	if len(fields.Bin) != 0 {
		switch fields.Bin[0] {
		case '"':
			var binary string
			if json.Unmarshal(fields.Bin, &binary) == nil && matchExecutable(binary) {
				return true
			}
		case '[':
			var binaries []json.RawMessage
			_ = json.Unmarshal(fields.Bin, &binaries)
			for _, entry := range binaries {
				switch entry[0] {
				case '"':
					var binary string
					if json.Unmarshal(entry, &binary) == nil && matchExecutable(binary) {
						return true
					}
				case '[':
					exe, alias := searchCommandTuple(entry)
					if matchExecutable(exe) || match(alias) {
						return true
					}
				}
			}
		}
	}
	if len(fields.Shortcuts) != 0 && fields.Shortcuts[0] == '[' {
		var shortcuts []json.RawMessage
		_ = json.Unmarshal(fields.Shortcuts, &shortcuts)
		for _, entry := range shortcuts {
			_, title := searchCommandTuple(entry)
			if match(title) {
				return true
			}
		}
	}
	return false
}

func searchCommandTuple(data json.RawMessage) (executable, label string) {
	// Fixed arrays skip trailing arguments and icons during decoding.
	var parts [2]json.RawMessage
	if json.Unmarshal(data, &parts) != nil {
		return "", ""
	}
	if len(parts[0]) != 0 {
		_ = json.Unmarshal(parts[0], &executable)
	}
	if len(parts[1]) != 0 {
		_ = json.Unmarshal(parts[1], &label)
	}
	return executable, label
}

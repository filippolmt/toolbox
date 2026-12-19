package build

import "strings"

type smokeCommand struct {
	line int
	text string
}

// smokeCommands joins backslash-continued lines into one command each,
// keeping the number of its first line; comment lines are dropped.
func smokeCommands(src string) []smokeCommand {
	var out []smokeCommand
	var cur *smokeCommand
	for i, line := range strings.Split(src, "\n") {
		if cur == nil {
			if strings.HasPrefix(strings.TrimSpace(line), "#") {
				continue
			}
			out = append(out, smokeCommand{line: i + 1})
			cur = &out[len(out)-1]
		}
		trimmed := strings.TrimSuffix(line, `\`)
		cur.text += trimmed
		if trimmed == line {
			cur = nil
		}
	}
	return out
}

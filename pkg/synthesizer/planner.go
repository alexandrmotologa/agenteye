package synthesizer

import (
	"regexp"
	"strings"

	"github.com/alexandrmotologa/agenteye/pkg/vlm"
)

var (
	quotedRe = regexp.MustCompile(`["']([^"']+)["']`)
	codeRe   = regexp.MustCompile(`\b([A-Z]{2,}[A-Z0-9]{1,})\b`)
)

// PlanStory splits a multi-clause natural language user story into ordered atomic test steps.
func PlanStory(story string) []vlm.PlannedStep {
	clauses := splitStoryClauses(story)
	steps := make([]vlm.PlannedStep, 0, len(clauses))

	for i, raw := range clauses {
		clause := strings.TrimSpace(raw)
		if clause == "" {
			continue
		}
		action := classifyClause(clause)
		val := extractClauseValue(clause, action)
		steps = append(steps, vlm.PlannedStep{
			Order:       i + 1,
			Action:      action,
			Instruction: clause,
			Value:       val,
		})
	}
	return steps
}

func splitStoryClauses(story string) []string {
	var clauses []string
	var cur strings.Builder
	inQuote := rune(0)

	runes := []rune(story)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if inQuote != 0 {
			cur.WriteRune(r)
			if r == inQuote {
				inQuote = 0
			}
			continue
		}
		if r == '"' || r == '\'' {
			inQuote = r
			cur.WriteRune(r)
			continue
		}
		if r == ',' || r == ';' || r == '\n' {
			clauses = append(clauses, cur.String())
			cur.Reset()
			continue
		}
		// Check " and then ", " then ", " and " outside quotes
		rest := strings.ToLower(string(runes[i:]))
		if strings.HasPrefix(rest, " and then ") {
			clauses = append(clauses, cur.String())
			cur.Reset()
			i += len(" and then ") - 1
			continue
		}
		if strings.HasPrefix(rest, " then ") {
			clauses = append(clauses, cur.String())
			cur.Reset()
			i += len(" then ") - 1
			continue
		}
		if strings.HasPrefix(rest, " and ") {
			clauses = append(clauses, cur.String())
			cur.Reset()
			i += len(" and ") - 1
			continue
		}
		cur.WriteRune(r)
	}
	if cur.Len() > 0 {
		clauses = append(clauses, cur.String())
	}
	return clauses
}

func classifyClause(clause string) string {
	low := strings.ToLower(clause)
	switch {
	case strings.HasPrefix(low, "verify ") || strings.HasPrefix(low, "assert ") || strings.HasPrefix(low, "check ") || strings.HasPrefix(low, "confirm "):
		if strings.Contains(low, "url") {
			return "assert_url"
		}
		if strings.Contains(low, "visible") && !strings.Contains(low, "\"") && !strings.Contains(low, "'") {
			return "assert_visible"
		}
		return "assert_text"
	case strings.Contains(low, "select ") || strings.Contains(low, "choose "):
		return "select"
	case strings.Contains(low, "press "):
		return "press"
	case strings.Contains(low, "hover "):
		return "hover"
	case strings.Contains(low, "enter ") || strings.Contains(low, "type ") || strings.Contains(low, "fill "):
		return "fill"
	default:
		return "click"
	}
}

func extractClauseValue(clause, action string) string {
	if m := quotedRe.FindStringSubmatch(clause); len(m) == 2 {
		return m[1]
	}
	if m := codeRe.FindStringSubmatch(clause); len(m) == 2 {
		return m[1]
	}
	low := strings.ToLower(clause)
	for _, kw := range []string{" is ", " shows ", " with ", " as "} {
		if idx := strings.Index(low, kw); idx >= 0 {
			val := strings.TrimSpace(clause[idx+len(kw):])
			return strings.Trim(val, ".,; ")
		}
	}
	if action == "press" {
		fields := strings.Fields(clause)
		if len(fields) > 0 {
			return fields[len(fields)-1]
		}
	}
	return ""
}

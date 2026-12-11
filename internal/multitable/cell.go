package multitable

import (
	"encoding/json"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/textutil"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/urltext"
)

var userID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,36}$`)

func unique(values []string) []string {
	result := []string{}
	seen := map[string]bool{}
	for _, value := range values {
		if !seen[value] {
			result = append(result, value)
			seen[value] = true
		}
	}
	return result
}
func stringsValue(value any) ([]string, bool) {
	switch values := value.(type) {
	case []string:
		return values, true
	case []any:
		result := make([]string, len(values))
		for i, value := range values {
			text, ok := value.(string)
			if !ok {
				return nil, false
			}
			result[i] = text
		}
		return result, true
	}
	return nil, false
}
func number(value any) (float64, bool) {
	switch v := value.(type) {
	case json.Number:
		n, err := v.Float64()
		return n, err == nil && !math.IsNaN(n) && !math.IsInf(n, 0)
	case float64:
		return v, !math.IsNaN(v) && !math.IsInf(v, 0)
	case int:
		return float64(v), true
	case int64:
		return float64(v), true
	}
	return 0, false
}
func PythonString(value any) string {
	if v, ok := value.(string); ok {
		return v
	}
	if v, ok := value.(bool); ok {
		if v {
			return "True"
		}
		return "False"
	}
	if value == nil {
		return "None"
	}
	if values, ok := stringsValue(value); ok {
		parts := make([]string, len(values))
		for i, value := range values {
			quoted := strconv.Quote(value)
			quoted = quoted[1 : len(quoted)-1]
			quote := "'"
			if strings.Contains(value, "'") && !strings.Contains(value, `"`) {
				quote = `"`
			} else {
				quoted = strings.ReplaceAll(quoted, `\"`, `"`)
				quoted = strings.ReplaceAll(quoted, "'", `\'`)
			}
			parts[i] = quote + quoted + quote
		}
		return "[" + strings.Join(parts, ", ") + "]"
	}
	if n, ok := value.(float64); ok {
		value = floatNumber(n)
	}
	raw, err := jsonio.PythonJSON(value)
	if err != nil {
		return ""
	}
	return string(raw)
}
func floatNumber(value float64) json.Number {
	text := strconv.FormatFloat(value, 'g', -1, 64)
	if !strings.ContainsAny(text, ".eE") {
		text += ".0"
	}
	return json.Number(text)
}
func parseNumber(value string) (json.Number, bool) {
	value = strings.Map(func(r rune) rune {
		if r > 127 && unicode.IsDigit(r) {
			for _, interval := range unicode.Digit.R16 {
				if uint32(r) >= uint32(interval.Lo) && uint32(r) <= uint32(interval.Hi) && (uint32(r)-uint32(interval.Lo))%uint32(interval.Stride) == 0 {
					return '0' + rune((uint32(r)-uint32(interval.Lo))/uint32(interval.Stride)%10)
				}
			}
			for _, interval := range unicode.Digit.R32 {
				if uint32(r) >= interval.Lo && uint32(r) <= interval.Hi && (uint32(r)-interval.Lo)%interval.Stride == 0 {
					return '0' + rune((uint32(r)-interval.Lo)/interval.Stride%10)
				}
			}
		}
		return r
	}, textutil.Trim(value))
	if strings.ContainsAny(value, "xXpP") {
		return "", false
	}
	for i, c := range []byte(value) {
		if c == '_' && (i == 0 || i+1 == len(value) || value[i-1] < '0' || value[i-1] > '9' || value[i+1] < '0' || value[i+1] > '9') {
			return "", false
		}
	}
	n, err := strconv.ParseFloat(strings.ReplaceAll(value, "_", ""), 64)
	if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
		return "", false
	}
	return floatNumber(n), true
}
func cellError(field Field) error {
	return invalid("invalid_cell", "字段「"+field.Name+"」的值不符合 "+field.Type+" 类型")
}
func Cell(field Field, value any, convert bool) (any, error) {
	if value == nil || value == "" {
		return nil, nil
	}
	switch field.Type {
	case "text":
		if convert {
			if _, ok := number(value); ok {
				value = PythonString(value)
			} else if _, ok := value.(bool); ok {
				value = PythonString(value)
			}
		}
		if text, ok := value.(string); ok && utf8.RuneCountInString(text) <= 10000 {
			return text, nil
		}
	case "number":
		if text, ok := value.(string); ok && convert {
			if n, ok := parseNumber(text); ok {
				value = n
			}
		}
		if _, ok := number(value); ok {
			return value, nil
		}
	case "checkbox":
		if text, ok := value.(string); ok && convert {
			switch strings.ToLower(text) {
			case "true", "1":
				value = true
			case "false", "0":
				value = false
			}
		}
		if _, ok := value.(bool); ok {
			return value, nil
		}
	case "date":
		if text, ok := value.(string); ok && len(text) == 10 {
			date, err := time.Parse("2006-01-02", text)
			if err == nil && date.Year() >= 1 && date.Format("2006-01-02") == text {
				return text, nil
			}
		}
	case "url":
		if text, ok := value.(string); ok && utf8.RuneCountInString(text) <= 8192 {
			safe := true
			for _, r := range text {
				if r < 32 {
					safe = false
				}
			}
			if safe {
				parsed, err := urltext.Split(text)
				if err == nil && (strings.ToLower(parsed.Scheme) == "mailto" || ((strings.ToLower(parsed.Scheme) == "http" || strings.ToLower(parsed.Scheme) == "https") && parsed.Hostname != "")) {
					return text, nil
				}
			}
		}
	case "single", "multi":
		options := map[string]bool{}
		for _, option := range field.Options {
			options[option.ID] = true
		}
		if text, ok := value.(string); ok && convert && !options[text] {
			for _, option := range field.Options {
				if option.Label == text {
					value = option.ID
					break
				}
			}
		}
		if field.Type == "single" {
			if text, ok := value.(string); ok && options[text] {
				return text, nil
			}
		} else {
			if text, ok := value.(string); ok && convert {
				selected := []string{}
				for _, part := range strings.Split(text, ";") {
					part = textutil.Trim(part)
					if part == "" {
						continue
					}
					id := part
					for _, option := range field.Options {
						if option.Label == part {
							id = option.ID
							break
						}
					}
					selected = append(selected, id)
				}
				value = selected
			}
			if selected, ok := stringsValue(value); ok {
				valid := true
				for _, id := range selected {
					valid = valid && options[id]
				}
				if valid {
					return unique(selected), nil
				}
			}
		}
	case "person":
		multiple := field.Config.IsMultiple()
		if values, ok := stringsValue(value); ok && len(values) == 0 {
			return nil, nil
		}
		if text, ok := value.(string); ok && convert {
			parts := []string{}
			for _, part := range strings.Split(text, ";") {
				if trimmed := textutil.Trim(part); trimmed != "" {
					parts = append(parts, trimmed)
				}
			}
			if multiple {
				value = parts
			} else if len(parts) == 1 {
				value = parts[0]
			}
		}
		if convert && !multiple {
			if values, ok := stringsValue(value); ok && len(values) == 1 {
				value = values[0]
			}
		}
		if convert && multiple {
			if text, ok := value.(string); ok && userID.MatchString(text) {
				value = []string{text}
			}
		}
		if multiple {
			if values, ok := stringsValue(value); ok && len(values) > 0 && len(values) <= 50 {
				valid := true
				for _, id := range values {
					valid = valid && userID.MatchString(id)
				}
				if valid {
					return unique(values), nil
				}
			}
		} else if text, ok := value.(string); ok && userID.MatchString(text) {
			return text, nil
		}
	case "attachment", "note":
		if text, ok := value.(string); ok && convert {
			parts := []string{}
			for _, part := range strings.Split(text, ";") {
				if trimmed := textutil.Trim(part); trimmed != "" {
					parts = append(parts, trimmed)
				}
			}
			value = parts
		}
		if values, ok := stringsValue(value); ok && len(values) <= 100 {
			valid := true
			for _, id := range values {
				n := utf8.RuneCountInString(id)
				valid = valid && n > 0 && n <= 36
			}
			if valid {
				return unique(values), nil
			}
		}
	}
	return nil, cellError(field)
}

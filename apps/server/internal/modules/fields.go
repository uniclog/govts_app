package modules

import (
	"math"
	"math/big"
	"regexp"
	"strconv"
	"strings"

	api "uniclog.io/sonoryx/sdk/modules"
)

func validField(field api.Field) bool {
	if strings.TrimSpace(field.Label) == "" || len(field.Label) > 128 {
		return false
	}
	if field.Kind != "select" && field.Options != nil {
		return false
	}
	if field.Kind != "number" && (field.Min != nil || field.Max != nil || field.Step != nil) {
		return false
	}
	switch field.Kind {
	case "text", "textarea", "checkbox":
	case "secret":
		return field.Default == ""
	case "select":
		if len(field.Options) == 0 {
			return false
		}
		seen := make(map[string]bool, len(field.Options))
		for _, option := range field.Options {
			if strings.TrimSpace(option.Value) == "" || len(option.Value) > 4096 || seen[option.Value] ||
				strings.TrimSpace(option.Label) == "" || len(option.Label) > 128 {
				return false
			}
			seen[option.Value] = true
		}
	case "number":
		if field.Min != nil && field.Max != nil && *field.Min > *field.Max {
			return false
		}
		if field.Step != nil && *field.Step <= 0 {
			return false
		}
	default:
		return false
	}
	return field.Default == "" || validFieldValue(field, field.Default, false)
}

func validFieldValue(field api.Field, value string, required bool) bool {
	if len(value) > 4096 || (required && strings.TrimSpace(value) == "") {
		return false
	}
	if field.Kind == "checkbox" {
		return value == "true" || (!required && value == "false")
	}
	if value == "" {
		return true
	}
	switch field.Kind {
	case "select":
		for _, option := range field.Options {
			if option.Value == value {
				return true
			}
		}
		return false
	case "number":
		return validNumber(field, value)
	default:
		return true
	}
}

var decimalNumber = regexp.MustCompile(`^-?(?:[0-9]+(?:\.[0-9]+)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?$`)

func validNumber(field api.Field, value string) bool {
	if !decimalNumber.MatchString(value) {
		return false
	}
	n, err := strconv.ParseFloat(value, 64)
	if err != nil || math.IsInf(n, 0) || (field.Min != nil && n < *field.Min) || (field.Max != nil && n > *field.Max) {
		return false
	}
	if field.Step == nil {
		return true
	}
	// Match decimal steps exactly, including values such as 0.3 with step 0.1.
	offset, ok := new(big.Rat).SetString(value)
	if !ok {
		return false
	}
	if field.Min != nil {
		offset.Sub(offset, decimalRatio(*field.Min))
	}
	return offset.Quo(offset, decimalRatio(*field.Step)).IsInt()
}

func decimalRatio(n float64) *big.Rat {
	ratio, _ := new(big.Rat).SetString(strconv.FormatFloat(n, 'g', -1, 64))
	return ratio
}

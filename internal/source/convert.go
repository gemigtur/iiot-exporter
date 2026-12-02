package source

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// ToFloat64 converts common OPC UA / MQTT / JSON value types to float64.
func ToFloat64(val any) (float64, error) {
	switch v := val.(type) {
	case nil:
		return 0, fmt.Errorf("nil value")
	case bool:
		if v {
			return 1, nil
		}
		return 0, nil
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return 0, fmt.Errorf("non-finite float64: %v", v)
		}
		return v, nil
	case float32:
		f := float64(v)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, fmt.Errorf("non-finite float32: %v", v)
		}
		return f, nil
	case int:
		return float64(v), nil
	case int8:
		return float64(v), nil
	case int16:
		return float64(v), nil
	case int32:
		return float64(v), nil
	case int64:
		return float64(v), nil
	case uint:
		return float64(v), nil
	case uint8:
		return float64(v), nil
	case uint16:
		return float64(v), nil
	case uint32:
		return float64(v), nil
	case uint64:
		return float64(v), nil
	case json.Number:
		return v.Float64()
	case string:
		return parseStringValue(v)
	case []byte:
		return parseStringValue(string(v))
	default:
		return 0, fmt.Errorf("unsupported value type %T", val)
	}
}

// ExtractBit extracts the 0-indexed bit from an integer-like value and returns 0.0 or 1.0.
func ExtractBit(val any, bit int) (float64, error) {
	if bit < 0 || bit > 63 {
		return 0, fmt.Errorf("bit index %d out of range [0, 63]", bit)
	}

	var bits uint64
	switch v := val.(type) {
	case uint64:
		bits = v
	case uint32:
		bits = uint64(v)
	case uint16:
		bits = uint64(v)
	case uint8:
		bits = uint64(v)
	case uint:
		bits = uint64(v)
	case int64:
		bits = uint64(v)
	case int32:
		bits = uint64(uint32(v))
	case int16:
		bits = uint64(uint16(v))
	case int8:
		bits = uint64(uint8(v))
	case int:
		bits = uint64(v)
	case json.Number:
		i, err := v.Int64()
		if err != nil {
			return 0, fmt.Errorf("extract_bit requires integer value: %w", err)
		}
		bits = uint64(i)
	case float64:
		if math.Trunc(v) != v || math.IsNaN(v) || math.IsInf(v, 0) {
			return 0, fmt.Errorf("extract_bit requires integer value, got %v", v)
		}
		bits = uint64(int64(v))
	case string:
		s := strings.TrimSpace(v)
		if u, err := strconv.ParseUint(s, 0, 64); err == nil {
			bits = u
		} else if i, err := strconv.ParseInt(s, 0, 64); err == nil {
			bits = uint64(i)
		} else {
			return 0, fmt.Errorf("extract_bit requires integer string, got %q", v)
		}
	default:
		return 0, fmt.Errorf("extract_bit unsupported for type %T", val)
	}

	if (bits>>uint(bit))&1 == 1 {
		return 1, nil
	}
	return 0, nil
}

// ParsePayload parses a raw MQTT payload. When jsonPath is set, it extracts the value at the
// dot-separated path (supporting object keys and numeric array indices).
func ParsePayload(payload []byte, jsonPath string) (any, error) {
	trimmed := bytes.TrimSpace(payload)
	if len(trimmed) == 0 {
		return nil, fmt.Errorf("empty payload")
	}

	if jsonPath == "" {
		return parseStringValue(string(trimmed))
	}

	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()

	var doc any
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("decode json payload: %w", err)
	}

	return walkJSONPath(doc, jsonPath)
}

func walkJSONPath(doc any, path string) (any, error) {
	curr := doc
	for _, segment := range strings.Split(path, ".") {
		switch node := curr.(type) {
		case map[string]any:
			next, ok := node[segment]
			if !ok {
				return nil, fmt.Errorf("json path %q: key %q not found", path, segment)
			}
			curr = next
		case []any:
			idx, err := strconv.Atoi(segment)
			if err != nil || idx < 0 || idx >= len(node) {
				return nil, fmt.Errorf("json path %q: invalid array index %q", path, segment)
			}
			curr = node[idx]
		default:
			return nil, fmt.Errorf("json path %q: cannot traverse %T at %q", path, curr, segment)
		}
	}
	return curr, nil
}

func parseStringValue(raw string) (float64, error) {
	s := strings.TrimSpace(raw)
	s = strings.Trim(s, `"`)
	if s == "" {
		return 0, fmt.Errorf("empty value")
	}

	if f, err := strconv.ParseFloat(s, 64); err == nil {
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, fmt.Errorf("non-finite float %q", s)
		}
		return f, nil
	}

	switch strings.ToLower(s) {
	case "true", "on", "yes":
		return 1, nil
	case "false", "off", "no":
		return 0, nil
	}

	return 0, fmt.Errorf("cannot parse %q as number or bool", raw)
}

// ApplyTransform applies optional linear scaling: (val * scale / divideBy) + offset.
func ApplyTransform(val float64, scale, divideBy, offset *float64) (float64, error) {
	if scale != nil {
		val *= *scale
	}
	if divideBy != nil {
		if *divideBy == 0 {
			return 0, fmt.Errorf("divide_by cannot be zero")
		}
		val /= *divideBy
	}
	if offset != nil {
		val += *offset
	}
	if math.IsNaN(val) || math.IsInf(val, 0) {
		return 0, fmt.Errorf("transformed value is non-finite: %v", val)
	}
	return val, nil
}

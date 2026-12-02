package source

import (
	"encoding/json"
	"testing"
)

func TestToFloat64(t *testing.T) {
	cases := []struct {
		in   any
		want float64
	}{
		{true, 1},
		{false, 0},
		{int32(42), 42},
		{uint16(7), 7},
		{float32(1.5), 1.5},
		{float64(-3.25), -3.25},
		{json.Number("99.5"), 99.5},
		{"12.34", 12.34},
		{"on", 1},
		{"false", 0},
	}

	for _, tc := range cases {
		got, err := ToFloat64(tc.in)
		if err != nil {
			t.Errorf("ToFloat64(%v) unexpected error: %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("ToFloat64(%v) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestExtractBit(t *testing.T) {
	// 0b1010 = 10 -> bit 0 is 0, bit 1 is 1, bit 3 is 1
	val, err := ExtractBit(uint32(10), 1)
	if err != nil || val != 1 {
		t.Fatalf("expected bit 1 of 10 to be 1, got %v (err=%v)", val, err)
	}
	val, err = ExtractBit(uint32(10), 2)
	if err != nil || val != 0 {
		t.Fatalf("expected bit 2 of 10 to be 0, got %v (err=%v)", val, err)
	}
	if _, err := ExtractBit(3.14, 0); err == nil {
		t.Fatal("expected error for non-integer float")
	}
}

func TestParsePayload(t *testing.T) {
	raw, err := ParsePayload([]byte("  23.5 \n"), "")
	if err != nil || raw != 23.5 {
		t.Fatalf("plain numeric payload failed: got %v (err=%v)", raw, err)
	}

	jsonPayload := []byte(`{"sensor":{"readings":[{"temp":41.2},{"temp":42.8}]}}`)
	raw, err = ParsePayload(jsonPayload, "sensor.readings.1.temp")
	if err != nil {
		t.Fatalf("json path failed: %v", err)
	}
	got, err := ToFloat64(raw)
	if err != nil || got != 42.8 {
		t.Fatalf("expected 42.8, got %v (err=%v)", got, err)
	}

	if _, err := ParsePayload(jsonPayload, "sensor.missing"); err == nil {
		t.Fatal("expected error for missing json path")
	}
}

func TestApplyTransform(t *testing.T) {
	f := func(v float64) *float64 { return &v }

	// 803 / 10 = 80.3
	got, err := ApplyTransform(803, nil, f(10), nil)
	if err != nil || got != 80.3 {
		t.Fatalf("divide_by 10: got %v (err=%v), want 80.3", got, err)
	}

	// scale + offset: 25 * 1.8 + 32 = 77
	got, err = ApplyTransform(25, f(1.8), nil, f(32))
	if err != nil || got != 77 {
		t.Fatalf("scale+offset: got %v (err=%v), want 77", got, err)
	}

	// scale + divide_by + offset: 803 * 1 / 10 + (-0.3) = 80.0
	got, err = ApplyTransform(803, f(1), f(10), f(-0.3))
	if err != nil || got != 80.0 {
		t.Fatalf("combined transform: got %v (err=%v), want 80.0", got, err)
	}

	// divide by zero rejected
	if _, err := ApplyTransform(10, nil, f(0), nil); err == nil {
		t.Fatal("expected error for divide_by 0")
	}
}

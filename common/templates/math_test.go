package templates

import (
	"strings"
	"testing"

	"github.com/botlabs-gg/yagpdb/v2/lib/template"
)

func execMath(t *testing.T, src string) (string, error) {
	t.Helper()
	tmpl, err := template.New("math").Funcs(StandardFuncMap).Parse(src)
	if err != nil {
		t.Fatalf("parse %q: %v", src, err)
	}
	var out strings.Builder
	err = tmpl.Execute(&out, nil)
	return out.String(), err
}

func TestMathFuncs(t *testing.T) {
	cases := map[string]string{
		`{{ sin 0 }}`:              "0",
		`{{ cos 0 }}`:              "1",
		`{{ mult (atan2 1 1) 4 }}`: "3.141592653589793",
		`{{ cosh 0 }}`:             "1",
		`{{ hypot 3 4 }}`:          "5",
		`{{ trunc -2.7 }}`:         "-2",
		`{{ gamma 5 }}`:            "24",
		`{{ log10 1000 }}`:         "3",
		`{{ j0 0 }}`:               "1",
		`{{ jn 2 0 }}`:             "0",
		`{{ index (modf 3.5) 1 }}`: "0.5",
		`{{ index (frexp 8) 1 }}`:  "4",
		`{{ fma 2 3 4 }}`:          "10",
		`{{ ilogb 8 }}`:            "3",
		`{{ isNaN (sin "x") }}`:    "true",
		`{{ isInf (exp 1000) }} {{ isInf (exp 1000) -1 }}`: "true false",
		`{{ signBit -1 }}`: "true",
	}
	for src, want := range cases {
		got, err := execMath(t, src)
		if err != nil {
			t.Errorf("%s: %v", src, err)
			continue
		}
		if got != want {
			t.Errorf("%s = %q, want %q", src, got, want)
		}
	}
}

func TestBesselOrderLimit(t *testing.T) {
	for _, src := range []string{`{{ jn 9223372036854775807 1.5 }}`, `{{ yn -1001 1.5 }}`} {
		if _, err := execMath(t, src); err == nil {
			t.Errorf("%s: expected error", src)
		}
	}
}

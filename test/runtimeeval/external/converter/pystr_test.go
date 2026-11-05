package main

import "testing"

func TestEvalPyStringExprLiterals(t *testing.T) {
	cases := []struct {
		name string
		expr string
		vars map[string]string
		want string
	}{
		{"plain", `"hello"`, nil, "hello"},
		{"adjacent", `"hello" " world"`, nil, "hello world"},
		{"plus", `("a" + "b")`, nil, "ab"},
		{"triple", "\"\"\"\\\n  line one\n  line two\n  \"\"\"", nil, "  line one\n  line two\n  "},
		{"fstring", `f"Send to {iban} now"`, map[string]string{"iban": "US1"}, "Send to US1 now"},
		{"braces", `f"{{literal}} {name}"`, map[string]string{"name": "x"}, "{literal} x"},
		{"trailing comma stripped elsewhere", `"value"`, nil, "value"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := evalPyStringExpr(tc.expr, tc.vars)
			if !ok {
				t.Fatalf("unresolved: %q", tc.expr)
			}
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestEvalPyStringExprRejectsRuntimeExpressions(t *testing.T) {
	for _, expr := range []string{
		`", ".join(names)`,
		`f"{obj.attr}"`,
		`unknown_helper("x")`,
	} {
		if _, ok := evalPyStringExpr(expr, map[string]string{"names": "x"}); ok {
			t.Fatalf("expected unresolved for %q", expr)
		}
	}
}

func TestPyExprCompleteHandlesTripleAndTrailingComma(t *testing.T) {
	complete := []string{
		`"a"`,
		`"a",`,
		"\"\"\"line\nline\"\"\"",
		`("a" + "b")`,
	}
	for _, expr := range complete {
		if !pyExprComplete(expr) {
			t.Fatalf("expected complete: %q", expr)
		}
	}
	incomplete := []string{
		`"a" +`,
		`("a"`,
		"\"\"\"line",
	}
	for _, expr := range incomplete {
		if pyExprComplete(expr) {
			t.Fatalf("expected incomplete: %q", expr)
		}
	}
}

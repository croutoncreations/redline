package core

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"strings"
	"testing"
)

// The timeline shows the label as it is, so a run event the service records
// without one reaches the phone as an identifier such as
// "usage_limit.reached". The types are read from the source so that a new one
// cannot be added without its words.
func TestEveryServiceRunEventHasALabel(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "../../internal/domain/task.go", nil, 0)
	if err != nil {
		t.Fatalf("parse run event types: %v", err)
	}
	found := 0
	ast.Inspect(file, func(node ast.Node) bool {
		spec, ok := node.(*ast.ValueSpec)
		if !ok {
			return true
		}
		for i, name := range spec.Names {
			if !strings.HasPrefix(name.Name, "RunEvent") || i >= len(spec.Values) {
				continue
			}
			literal, ok := spec.Values[i].(*ast.BasicLit)
			if !ok {
				continue
			}
			eventType, err := strconv.Unquote(literal.Value)
			if err != nil {
				t.Fatalf("%s: %v", name.Name, err)
			}
			found++
			if runEventLabels[eventType] == "" {
				t.Errorf("%s (%q) has no label", name.Name, eventType)
			}
		}
		return true
	})
	if found == 0 {
		t.Fatal("found no run event types")
	}
}

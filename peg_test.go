package main

import (
	"bytes"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	gotoken "go/token"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pointlander/peg/tree"
)

func TestGetIORejectsOutputAliasingInput(t *testing.T) {
	originalFlags, originalOutput := flag.CommandLine, *outputFile
	t.Cleanup(func() {
		flag.CommandLine, *outputFile = originalFlags, originalOutput
	})

	for _, useLink := range []bool{false, true} {
		name := "same path"
		if useLink {
			name = "hard link"
		}
		t.Run(name, func(t *testing.T) {
			const grammar = "package p\ntype T Peg {}\nGrammar <- !.\n"
			input := filepath.Join(t.TempDir(), "grammar.peg")
			if err := os.WriteFile(input, []byte(grammar), 0o600); err != nil {
				t.Fatal(err)
			}
			output := input
			if useLink {
				output = input + ".link"
				if err := os.Link(input, output); err != nil {
					t.Skipf("cannot create hard link: %v", err)
				}
			}
			flag.CommandLine = flag.NewFlagSet("peg", flag.ContinueOnError)
			if err := flag.CommandLine.Parse([]string{input}); err != nil {
				t.Fatal(err)
			}
			*outputFile = output
			_, _, closeAll, err := getIO()
			if err == nil {
				closeAll()
				t.Error("getIO accepted an output that aliases its input")
			}
			contents, err := os.ReadFile(input)
			if err != nil {
				t.Fatal(err)
			}
			if string(contents) != grammar {
				t.Fatalf("input changed to %q", contents)
			}
		})
	}
}

func TestCorrect(t *testing.T) {
	buffer := `package p
type T Peg {}
Grammar <- !.
`
	p := &Peg[uint32]{Tree: tree.New(false, false, false), Buffer: buffer}
	_ = p.Init()
	err := p.Parse()
	if err != nil {
		t.Fatal(err)
	}

	p = &Peg[uint32]{Tree: tree.New(false, false, false), Buffer: buffer}
	_ = p.Init(Size[uint32](1 << 15))
	err = p.Parse()
	if err != nil {
		t.Fatal(err)
	}
}

func TestNoSpacePackage(t *testing.T) {
	buffer := `packagenospace
type T Peg {}
Grammar <- !.
`
	p := &Peg[uint32]{Tree: tree.New(false, false, false), Buffer: buffer}
	_ = p.Init(Size[uint32](1 << 15))
	err := p.Parse()
	if err == nil {
		t.Fatal("packagenospace was parsed without error")
	}
}

func TestNoSpaceType(t *testing.T) {
	buffer := `
package p
typenospace Peg {}
Grammar <- !.
`
	p := &Peg[uint32]{Tree: tree.New(false, false, false), Buffer: buffer}
	_ = p.Init(Size[uint32](1 << 15))
	err := p.Parse()
	if err == nil {
		t.Fatal("typenospace was parsed without error")
	}
}

func TestSame(t *testing.T) {
	buffer, err := os.ReadFile("peg.peg")
	if err != nil {
		t.Fatal(err)
	}

	p := &Peg[uint32]{Tree: tree.New(true, true, false), Buffer: string(buffer)}
	_ = p.Init(Size[uint32](1 << 15))
	if err = p.Parse(); err != nil {
		t.Fatal(err)
	}

	p.Execute()

	out := &bytes.Buffer{}
	_ = p.Compile("peg.peg.go", []string{"./peg", "-inline", "-switch", "peg.peg"}, out)

	bootstrap, err := os.ReadFile("peg.peg.go")
	if err != nil {
		t.Fatal(err)
	}

	if len(out.Bytes()) != len(bootstrap) {
		t.Fatal("code generated from peg.peg is not the same as .go")
	}

	for i, v := range out.Bytes() {
		if v != bootstrap[i] {
			t.Fatal("code generated from peg.peg is not the same as .go")
		}
	}
}

func TestStrict(t *testing.T) {
	tt := []string{
		// rule used but not defined
		`
package main
type test Peg {}
Begin <- begin !.
`,
		// rule defined but not used
		`
package main
type test Peg {}
Begin <- .
unused <- 'unused'
`,
		// left recursive rule
		`package main
type test Peg {}
Begin <- Begin 'x'
`,
	}

	for i, buffer := range tt {
		p := &Peg[uint32]{Tree: tree.New(false, false, false), Buffer: buffer}
		_ = p.Init(Size[uint32](1 << 15))
		if err := p.Parse(); err != nil {
			t.Fatal(err)
		}
		p.Execute()

		tempDir := t.TempDir()

		out := &bytes.Buffer{}
		p.Strict = true
		if err := p.Compile(tempDir, []string{"peg"}, out); err == nil {
			t.Fatalf("#%d: expected warning error", i)
		}
		p.Strict = false
		if err := p.Compile(tempDir, []string{"peg"}, out); err != nil {
			t.Fatalf("#%d: unexpected error (%v)", i, err)
		}
	}
}

func TestDuplicateRule(t *testing.T) {
	const grammar = `package p
type T Peg {}
Start <- Token !.
Token <- 'a'
Token <- 'b'
`
	for _, mode := range []struct {
		name   string
		strict bool
	}{
		{name: "default"},
		{name: "strict", strict: true},
	} {
		t.Run(mode.name, func(t *testing.T) {
			p := &Peg[uint32]{Tree: tree.New(false, false, false), Buffer: grammar}
			if err := p.Init(); err != nil {
				t.Fatal(err)
			}
			if err := p.Parse(); err != nil {
				t.Fatal(err)
			}
			p.Execute()
			p.Strict = mode.strict

			out := &bytes.Buffer{}
			err := p.Compile("grammar.peg.go", []string{"peg"}, out)
			if err == nil || !strings.Contains(err.Error(), `duplicate rule "Token"`) {
				t.Fatalf("Compile error = %v, want duplicate Token rule", err)
			}
			if out.Len() != 0 {
				t.Fatal("compiler emitted code for an invalid grammar")
			}
		})
	}
}

func TestCJKCharacter(t *testing.T) {
	buffer := `
package main

type DiceExprParser Peg {
}

Expr <- 'CJK' / '汉字' / 'test'
`
	p := &Peg[uint32]{Tree: tree.New(false, true, false), Buffer: buffer}
	_ = p.Init(Size[uint32](1 << 15))
	err := p.Parse()
	if err != nil {
		t.Fatal("cjk character test failed")
	}
}

func TestCheckAlwaysSucceeds(t *testing.T) {
	pegHeader := `
package main
type Test Peg {}
`

	testCases := []struct {
		name           string
		testRule       string
		expectedResult bool
	}{
		{
			name:           "Character expression does not always succeed (TypeChar)",
			testRule:       `A <- 'a'`,
			expectedResult: false,
		},
		{
			name:           "Star expression always succeeds (TypeStar)",
			testRule:       `A <- 'a'*`,
			expectedResult: true,
		},
		{
			name:           "Dot expression does not always succeed (TypeDot)",
			testRule:       `A <- .`,
			expectedResult: false,
		},
		{
			name:           "Range expression does not always succeed (TypeRange)",
			testRule:       `A <- [a-z]`,
			expectedResult: false,
		},
		{
			name:           "String expression does not always succeed (TypeString)",
			testRule:       `A <- "abc"`,
			expectedResult: false,
		},
		{
			name:           "Predicate expression does not always succeed (TypePredicate)",
			testRule:       `A <- &{ true } 'a'*`,
			expectedResult: false,
		},
		{
			name:           "StateChange expression does not always succeed (TypeStateChange)",
			testRule:       `A <- !{ false } 'a'*`,
			expectedResult: false,
		},
		{
			name:           "Action expression always succeeds (TypeAction)",
			testRule:       `A <- { } 'a'*`,
			expectedResult: true,
		},
		{
			name:           "Space expression does not always succeed (TypeSpace)",
			testRule:       `A <- ' '`,
			expectedResult: false,
		},
		{
			name:           "PeekFor expression does not always succeed (TypePeekFor)",
			testRule:       `A <- &'a'`,
			expectedResult: false,
		},
		{
			name:           "PeekNot expression does not always succeed (TypePeekNot)",
			testRule:       `A <- !'a'`,
			expectedResult: false,
		},
		{
			name:           "Plus expression does not always succeed (TypePlus)",
			testRule:       `A <- 'a'+`,
			expectedResult: false,
		},
		{
			name:           "Push expression always succeeds (TypePush)",
			testRule:       `A <- <'a'*>`,
			expectedResult: true,
		},
		{
			name:           "Nil expression always succeeds (TypeNil)",
			testRule:       `A <- `,
			expectedResult: true,
		},
		{
			name:           "Optional expression always succeeds (TypeQuery)",
			testRule:       `A <- 'b'?`,
			expectedResult: true,
		},
		{
			name:           "Nested star expression always succeeds",
			testRule:       `A <- ('a' / 'b')*`,
			expectedResult: true,
		},
		{
			name:           "Sequence with star always succeeds",
			testRule:       `A <- 'a'* 'b'*`,
			expectedResult: true,
		},
		{
			name:           "Sequence with non-star does not always succeed",
			testRule:       `A <- 'a'* 'b'`,
			expectedResult: false,
		},
		{
			name:           "Alternate with star always succeeds",
			testRule:       `A <- 'a' / 'b'*`,
			expectedResult: true,
		},
		{
			name:           "Alternate without star does not always succeed",
			testRule:       `A <- 'a' / 'b'`,
			expectedResult: false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			sourceCode := pegHeader + tc.testRule

			p := &Peg[uint32]{Tree: tree.New(false, true, true), Buffer: sourceCode}
			_ = p.Init(Size[uint32](1 << 15))
			if err := p.Parse(); err != nil {
				t.Fatal(err)
			}
			p.Execute()
			buf := &bytes.Buffer{}
			_ = p.Compile("", []string{"peg"}, buf)

			if len(p.RuleNames) == 0 {
				t.Fatal("No rules found in the parsed tree")
			}
			rule := p.RuleNames[0]
			actualResult := rule.CheckAlwaysSucceeds(p.Tree)
			if actualResult != tc.expectedResult {
				t.Errorf("Rule [%s]: expected CheckAlwaysSucceeds() = %v, got %v",
					tc.name, tc.expectedResult, actualResult)
			}
		})
	}
}

var pegFileContents = func(files []string) []string {
	contents := make([]string, len(files))
	for i, file := range files {
		input, err := os.ReadFile(file)
		if err != nil {
			panic(err)
		}
		contents[i] = string(input)
	}
	return contents
}([]string{
	"peg.peg",
	"grammars/c/c.peg",
	"grammars/calculator/calculator.peg",
	"grammars/fexl/fexl.peg",
	"grammars/java/java_1_7.peg",
})

func BenchmarkInitOnly(b *testing.B) {
	for b.Loop() {
		for _, peg := range pegFileContents {
			p := &Peg[uint32]{Tree: tree.New(true, true, false), Buffer: peg}
			_ = p.Init(Size[uint32](1 << 15))
		}
	}
}

func BenchmarkParse(b *testing.B) {
	pegs := make([]*Peg[uint32], len(pegFileContents))
	for i, content := range pegFileContents {
		p := &Peg[uint32]{Tree: tree.New(true, true, false), Buffer: content}
		_ = p.Init(Size[uint32](1 << 15))
		pegs[i] = p
	}

	for b.Loop() {
		for _, peg := range pegs {
			if err := peg.Parse(); err != nil {
				b.Fatal(err)
			}
			b.StopTimer()
			peg.Reset()
			b.StartTimer()
		}
	}
}

func BenchmarkParseAndReset(b *testing.B) {
	pegs := make([]*Peg[uint32], len(pegFileContents))
	for i, content := range pegFileContents {
		p := &Peg[uint32]{Tree: tree.New(true, true, false), Buffer: content}
		_ = p.Init(Size[uint32](1 << 15))
		pegs[i] = p
	}

	for b.Loop() {
		for _, peg := range pegs {
			if err := peg.Parse(); err != nil {
				b.Fatal(err)
			}
			peg.Reset()
		}
	}
}

func BenchmarkInitAndParse(b *testing.B) {
	for b.Loop() {
		for _, peg := range pegFileContents {
			p := &Peg[uint32]{Tree: tree.New(true, true, false), Buffer: peg}
			_ = p.Init(Size[uint32](1 << 15))
			if err := p.Parse(); err != nil {
				b.Fatal(err)
			}
		}
	}
}

func BenchmarkInitParseAndReset(b *testing.B) {
	for b.Loop() {
		for _, peg := range pegFileContents {
			p := &Peg[uint32]{Tree: tree.New(true, true, false), Buffer: peg}
			_ = p.Init(Size[uint32](1 << 15))
			if err := p.Parse(); err != nil {
				b.Fatal(err)
			}
			p.Reset()
		}
	}
}

func TestSwitchRedundantChecks(t *testing.T) {
	grammar := `package minimal

type Parser Peg {
}

OtherAttr <- [[A-Z_ 0-9]]+ _ ':' [^\n]*

_ <- [ \t]*
`
	p := &Peg[uint32]{Tree: tree.New(false, true, false), Buffer: grammar}
	_ = p.Init(Size[uint32](1 << 15))
	if err := p.Parse(); err != nil {
		t.Fatal(err)
	}
	p.Execute()

	out := &bytes.Buffer{}
	if err := p.Compile("minimal.go", []string{"./peg", "-switch", "minimal.peg"}, out); err != nil {
		t.Fatal(err)
	}

	generated := out.String()

	// Verify that case '0', ... '9' directly advances position without redundant checks or dead code
	case0 := "case '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':\n\t\t\t\t\t\tposition++"
	if !strings.Contains(generated, case0) {
		t.Errorf("expected clean case '0'...: position++, got:\n%s", generated)
	}
	if strings.Contains(generated, "c < '0' || c > '9'") {
		t.Errorf("generated code contains redundant range check for digits: %s", generated)
	}

	// Verify that switch cases with character match do not contain redundant if buffer[position] != ...
	charGrammar := `package testchar

type Parser Peg {
}

Rule <- ' ' / '\t' / [a-z]
`
	pChar := &Peg[uint32]{Tree: tree.New(false, true, false), Buffer: charGrammar}
	_ = pChar.Init(Size[uint32](1 << 15))
	if err := pChar.Parse(); err != nil {
		t.Fatal(err)
	}
	pChar.Execute()

	outChar := &bytes.Buffer{}
	if err := pChar.Compile("testchar.go", []string{"./peg", "-switch", "testchar.peg"}, outChar); err != nil {
		t.Fatal(err)
	}

	genChar := outChar.String()
	if strings.Contains(genChar, "case ' ':\n\t\t\t\t\t\tif buffer[position] != ' '") ||
		strings.Contains(genChar, "case ' ':\n\t\t\t\t\t\tif buffer[position] != rune(' ')") {
		t.Errorf("generated code contains redundant character check inside case: %s", genChar)
	}

	// Verify that the generated code parses cleanly and has no unused labels
	verifyLabels := func(filename, source string) {
		fset := gotoken.NewFileSet()
		file, err := parser.ParseFile(fset, filename, source, parser.AllErrors)
		if err != nil {
			t.Fatalf("failed to parse generated code %s: %v", filename, err)
		}
		labels := make(map[string]bool)
		gotos := make(map[string]bool)
		ast.Inspect(file, func(n ast.Node) bool {
			switch stmt := n.(type) {
			case *ast.LabeledStmt:
				labels[stmt.Label.Name] = true
			case *ast.BranchStmt:
				if stmt.Tok == gotoken.GOTO && stmt.Label != nil {
					gotos[stmt.Label.Name] = true
				}
			}
			return true
		})
		for l := range labels {
			if !gotos[l] {
				t.Errorf("%s contains unused label %s", filename, l)
			}
		}
	}

	verifyLabels("minimal.go", generated)
	verifyLabels("testchar.go", genChar)
}

func TestSwitchLookaheadAlternative(t *testing.T) {
	const grammar = "package main\ntype Parser Peg {}\nBegin <- !('A' / 'B' / !.) !.\n"
	p := &Peg[uint32]{Tree: tree.New(false, true, false), Buffer: grammar}
	if err := p.Init(); err != nil {
		t.Fatal(err)
	}
	if err := p.Parse(); err != nil {
		t.Fatal(err)
	}
	p.Execute()
	if err := p.Compile("test.go", []string{"peg", "-switch", "test.peg"}, new(bytes.Buffer)); err != nil {
		t.Fatal(err)
	}
}

func TestSwitchNullableAlternative(t *testing.T) {
	const grammar = `package main

type Parser Peg {
}

Begin <- (Signed / Spaced / Nested) !.
Signed <- 's' ('+' / '-' / ' '*) 'x'
Spaced <- 'q' ('+' / '-' / ' '?) 'x'
Nested <- 'n' (Inner / '+' / [d-z])
Inner <- ('a'* / 'b') 'c'
`
	const program = `package main

import "fmt"

func main() {
	for _, input := range []string{
		"s+x", "s-x", "s  x", "sx", "q+x", "q x", "qx", "nc", "naac", "n+", "nz",
		"s", "s+", "s+ x", "q  x", "nbc", "na",
	} {
		p := &Parser[uint32]{Buffer: input}
		if err := p.Init(); err != nil {
			panic(err)
		}
		fmt.Printf("%q %t\n", input, p.Parse() == nil)
	}
}
`
	const expected = `"s+x" true
"s-x" true
"s  x" true
"sx" true
"q+x" true
"q x" true
"qx" true
"nc" true
"naac" true
"n+" true
"nz" true
"s" false
"s+" false
"s+ x" false
"q  x" false
"nbc" false
"na" false
`

	for _, useSwitch := range []bool{false, true} {
		t.Run(fmt.Sprintf("switch=%t", useSwitch), func(t *testing.T) {
			p := &Peg[uint32]{Tree: tree.New(false, useSwitch, false), Buffer: grammar}
			if err := p.Init(); err != nil {
				t.Fatal(err)
			}
			if err := p.Parse(); err != nil {
				t.Fatal(err)
			}
			p.Execute()

			out := &bytes.Buffer{}
			if err := p.Compile("parser.go", []string{"peg"}, out); err != nil {
				t.Fatal(err)
			}

			dir := t.TempDir()
			parserFile, mainFile := filepath.Join(dir, "parser.go"), filepath.Join(dir, "main.go")
			if err := os.WriteFile(parserFile, out.Bytes(), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(mainFile, []byte(program), 0o600); err != nil {
				t.Fatal(err)
			}

			got, err := exec.Command("go", "run", parserFile, mainFile).CombinedOutput()
			if err != nil {
				t.Fatalf("%v\n%s", err, got)
			}
			if string(got) != expected {
				t.Errorf("got:\n%s\nwant:\n%s", got, expected)
			}
		})
	}
}

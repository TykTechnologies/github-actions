// Command doconly reports whether the changes between two git revisions
// touch documentation only: Markdown files, and Go files whose code is
// unchanged apart from comments and whitespace.
//
// CI uses it to skip the long database-backed test matrix on PRs that only
// edit godoc comments. It is deliberately conservative: anything it cannot
// prove to be documentation counts as code.
//
// Usage:
//
//	doconly -base <rev> -head <rev>
//
// It prints a verdict per file and, when GITHUB_OUTPUT is set, writes
// docs_only=true|false to it. It exits non-zero only on its own errors.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"go/scanner"
	"go/token"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

func main() {
	base := flag.String("base", "", "base revision (use the merge base of the PR)")
	head := flag.String("head", "HEAD", "head revision")
	flag.Parse()

	if *base == "" {
		fmt.Fprintln(os.Stderr, "doconly: -base is required")
		os.Exit(2)
	}

	docsOnly, err := run(*base, *head)
	if err != nil {
		fmt.Fprintln(os.Stderr, "doconly:", err)
		os.Exit(1)
	}

	fmt.Printf("docs_only=%t\n", docsOnly)

	if path := os.Getenv("GITHUB_OUTPUT"); path != "" {
		f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0o644)
		if err != nil {
			fmt.Fprintln(os.Stderr, "doconly:", err)
			os.Exit(1)
		}
		defer f.Close()
		fmt.Fprintf(f, "docs_only=%t\n", docsOnly)
	}
}

func run(base, head string) (bool, error) {
	out, err := git("diff", "--name-status", "-z", "--no-renames", base, head)
	if err != nil {
		return false, err
	}

	fields := strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
	if len(fields) < 2 {
		fmt.Println("no changes: running full CI")
		return false, nil
	}
	if len(fields)%2 != 0 {
		return false, fmt.Errorf("unexpected git diff output: %d fields", len(fields))
	}

	// Cheap pass first: a file that is code by its name or status settles it
	// before any Go file is read.
	var goFiles []string
	for i := 0; i < len(fields); i += 2 {
		status, path := fields[i], fields[i+1]
		switch {
		case strings.HasSuffix(path, ".md"):
			fmt.Printf("docs %s %s (markdown)\n", status, path)
		case !strings.HasSuffix(path, ".go"):
			fmt.Printf("CODE %s %s (not Go or Markdown)\n", status, path)
			return false, nil
		case status != "M":
			fmt.Printf("CODE %s %s (Go file added or removed)\n", status, path)
			return false, nil
		default:
			goFiles = append(goFiles, path)
		}
	}

	for _, path := range goFiles {
		same, why, err := sameFile(base, head, path)
		if err != nil {
			return false, err
		}
		if !same {
			// One code change settles it; skip reading the remaining files.
			fmt.Printf("CODE M %s (%s)\n", path, why)
			return false, nil
		}
		fmt.Printf("docs M %s (comments/whitespace only)\n", path)
	}
	return true, nil
}

// sameFile reports whether a modified Go file changed only in comments and
// whitespace between base and head.
func sameFile(base, head, path string) (bool, string, error) {
	before, err := git("show", base+":"+path)
	if err != nil {
		return false, "", err
	}
	after, err := git("show", head+":"+path)
	if err != nil {
		return false, "", err
	}
	same, why := sameCode(before, after)
	return same, why, nil
}

func git(args ...string) ([]byte, error) {
	cmd := exec.Command("git", args...)
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
	}
	return out, nil
}

// sameCode reports whether two versions of a Go source file have the same
// tokens, with directive comments kept in place among them, so moving a
// directive counts too. Ordinary comments and whitespace are ignored;
// everything else, including comments that tools read, counts.
func sameCode(a, b []byte) (bool, string) {
	ta, err := fingerprint(a)
	if err != nil {
		return false, "old version does not scan: " + err.Error()
	}
	tb, err := fingerprint(b)
	if err != nil {
		return false, "new version does not scan: " + err.Error()
	}
	if ta.cgo || tb.cgo {
		// The comment above import "C" is C code.
		return bytes.Equal(a, b), "cgo file"
	}
	if !slices.Equal(ta.tokens, tb.tokens) {
		return false, "code, directive or annotation comment changed"
	}
	return true, ""
}

type fileprint struct {
	tokens []string
	cgo    bool
}

func fingerprint(src []byte) (fileprint, error) {
	var (
		p    fileprint
		errs scanner.ErrorList
		s    scanner.Scanner
	)
	fset := token.NewFileSet()
	file := fset.AddFile("", fset.Base(), len(src))
	s.Init(file, src, func(pos token.Position, msg string) { errs.Add(pos, msg) }, scanner.ScanComments)

	// Import state: 0 outside an import, 1 right after "import",
	// 2 inside a grouped import (...).
	importState := 0
	for {
		_, tok, lit := s.Scan()
		if tok == token.EOF {
			break
		}
		if tok == token.COMMENT {
			if isDirective(lit) {
				// In the token stream, so its position counts.
				p.tokens = append(p.tokens, "directive "+strings.TrimSpace(lit))
			}
			continue
		}
		var t string
		switch {
		case tok == token.SEMICOLON:
			// An explicit ";" and an inserted one (lit "\n") mean the same.
			t = ";"
		case tok.IsLiteral():
			t = tok.String() + " " + lit
		default:
			t = tok.String()
		}
		switch {
		case tok == token.IMPORT:
			importState = 1
		case importState == 1 && tok == token.LPAREN:
			importState = 2
		case importState == 2 && tok == token.RPAREN:
			importState = 0
		case importState > 0 && tok == token.STRING && unquote(lit) == "C":
			p.cgo = true
		case importState == 1 && tok == token.SEMICOLON:
			importState = 0
		}
		p.tokens = append(p.tokens, t)
	}
	if errs.Len() > 0 {
		return p, errs.Err()
	}
	return p, nil
}

// goDirective matches the "//tool:directive" form, as go/ast defines it.
var goDirective = regexp.MustCompile(`^//[a-z0-9]+:[a-z0-9]`)

// isDirective reports whether a comment is read by a tool rather than by
// people: compiler and build directives, linter suppressions (nolint,
// #nosec), generated-code markers, and swag (Swagger) annotations, which
// generate swagger.yml.
func isDirective(c string) bool {
	if strings.HasPrefix(c, "/*") {
		// Tools read line comments, but check each line of a block comment
		// too, so annotations moved into one still count.
		for _, line := range strings.Split(strings.TrimSuffix(strings.TrimPrefix(c, "/*"), "*/"), "\n") {
			if isDirectiveBody(strings.TrimLeft(line, " \t*")) {
				return true
			}
		}
		return false
	}
	if goDirective.MatchString(c) {
		return true
	}
	for _, prefix := range []string{"//line ", "//extern ", "//export "} {
		if strings.HasPrefix(c, prefix) {
			return true
		}
	}
	// "// nolint" with a space is used in this repo; swag annotations can be
	// indented.
	return isDirectiveBody(strings.TrimLeft(strings.TrimPrefix(c, "//"), " \t"))
}

// isDirectiveBody checks comment text with the comment markers and leading
// space removed.
func isDirectiveBody(body string) bool {
	for _, prefix := range []string{"nolint", "#nosec", "nosec", "+build", "go:", "Code generated ", "swagger:", "@"} {
		if strings.HasPrefix(body, prefix) {
			return true
		}
	}
	return false
}

// unquote returns the value of a Go string literal, or "" if it is not one.
func unquote(lit string) string {
	v, err := strconv.Unquote(lit)
	if err != nil {
		return ""
	}
	return v
}

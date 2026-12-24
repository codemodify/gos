package main

import (
	"archive/zip"
	"bytes"
	"debug/pe"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestRewriteSyntax(t *testing.T) {
	tests := []struct{ in, want string }{
		{`var a = {"x": 1}`, `var a = map[string]any{"x": 1}`},
		{`a := {}`, `a := map[string]any{}`},
		{`f(1, {"x": {"y": [1]}})`, `f(1, map[string]any{"x": map[string]any{"y": []int{1}}})`},
		{`return {"x": 1}, [x]`, `return map[string]any{"x": 1}, []any{x}`},
		{`var a = [1, "b"]`, `var a = []any{1, "b"}`},
		{`var a = [1, -2]`, `var a = []int{1, -2}`},
		{`var a = [1, 2.5]`, `var a = []float64{1, 2.5}`},
		{`var a = ["x", "y",]`, `var a = []string{"x", "y",}`},
		{`var a = [true, false]`, `var a = []bool{true, false}`},
		{`var a = [[1, 2], [3]]`, `var a = [][]int{[]int{1, 2}, []int{3}}`},
		{`for _, x := range ["a"] {`, `for _, x := range []string{"a"} {`},
		{"a := [\n1,\n2 // c\n]", "a := []int{\n1,\n2, // c\n}"},
		{"a := [\n`x\r\n` // c\n]", "a := []string{\n`x\r\n`, // c\n}"},
		{"a := {\n\"x\": 1\n}", "a := map[string]any{\n\"x\": 1,\n}"},
		{`var a = []`, `var a = []any{}`},
		{`var a = [b[0], c[1]]`, `var a = []any{b[0], c[1]}`},
		{"var a = [\n\t1,\n]\n", "var a = []int{\n\t1,\n}\n"},
		{`f(()=>{ g() })`, `f(func(){ g() })`},
		{`f(a, (x string)=>{ g() })`, `f(a, func(x string){ g() })`},
		{`f := (x int) int =>{ return x }`, `f := func(x int) int { return x }`},
		{`f := (x int) (*a.B, error) =>{ g() }`, `f := func(x int) (*a.B, error) { g() }`},
		{`var f = () => { g() }`, `var f = func()  { g() }`},
		{"#!/usr/bin/env gos\nvar a = 1", "///usr/bin/env gos\nvar a = 1"},
	}
	for _, test := range tests {
		if got := string(rewriteSyntax([]byte(test.in))); got != test.want {
			t.Errorf("%s\n got %s\nwant %s", test.in, got, test.want)
		}
	}
}

func TestRewriteSyntaxKeepsGo(t *testing.T) {
	for _, src := range []string{
		`var a = []int{1, 2}`,
		`var a = [2]string{"a", "b"}`,
		`var a = [...]int{1}`,
		`var a = [][]int{{1}, {2}}`,
		`var a = []*int{}`,
		`var a = []map[string]int{}`,
		`var a = []func(){}`,
		`type A = [2]int`,
		`f([]int{1}, [2]int{}, func([]int, [2]string) {})`,
		`a[0], b[c[1]] = d[1:], e[f[0]]`,
		`var a = map[string][]int{"x": {1, 2}}`,
		`var a = []T{{1, 2}, {3, 4}}`,
		"switch x {\ncase 1:\n{\n}\n}",
		`var a = "b = {c} = [d] (()=>{"`,
		"var a = `b = {c} = [d] (()=>{`",
		`// a = {b} = [c] (()=>{`,
	} {
		if got := string(rewriteSyntax([]byte(src))); got != src {
			t.Errorf("%s\nbecame %s", src, got)
		}
	}
}

func TestImports(t *testing.T) {
	tests := []struct {
		body    string
		want    []string
		notWant []string
	}{
		{`func main() { fmt.Println(os.Args) }`, []string{`"fmt"`, `"os"`}, nil},
		{`func main() { rand.IntN(3) }`, []string{`"math/rand/v2"`}, nil},
		{`func main() { rand.Intn(3) }`, []string{`"math/rand"`}, nil},
		{`func main() { rand.Read(nil) }`, []string{`"crypto/rand"`}, nil},
		{`func main() { template.New("") }`, []string{`"text/template"`}, nil},
		{`func main() { var os = t{}; os.x() }`, nil, []string{`"os"`}},
		{"import rand \"crypto/rand\"\nfunc main() { rand.Int() }", nil, []string{`"math/rand"`}},
	}
	for _, test := range tests {
		program, err := prepareProgram("a.gos", []byte(test.body))
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range test.want {
			if !strings.Contains(string(program.source), "import "+want) {
				t.Errorf("%s: %s not imported:\n%s", test.body, want, program.source)
			}
		}
		for _, notWant := range test.notWant {
			if strings.Contains(string(program.source), "import "+notWant) {
				t.Errorf("%s: %s imported:\n%s", test.body, notWant, program.source)
			}
		}
	}
}

// Go's own source must come out as it went in.
func TestRewriteSyntaxKeepsStandardLibrary(t *testing.T) {
	root, err := goCommand("", nil, "env", "GOROOT")
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	filepath.WalkDir(filepath.Join(strings.TrimSpace(root), "src"), func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		if _, err := parser.ParseFile(token.NewFileSet(), "", src, 0); err != nil {
			return nil // test data that isn't valid Go
		}
		checked++
		if !bytes.Equal(rewriteSyntax(src), src) {
			t.Errorf("changed: %s", path)
		}
		return nil
	})
	if checked < 1000 {
		t.Errorf("only %d files checked", checked)
	}
}

// runScript builds and runs a script in folder, and returns its output.
func runScript(t *testing.T, folder, script string, args ...string) (string, int) {
	t.Helper()
	binary, err := buildScript(t.TempDir(), filepath.Join(folder, "test.gos"), []byte(script))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(binary)
	cmd.Args = append([]string{"test.gos"}, args...)
	cmd.Dir = folder
	// for scripts that run themselves: OpenBSD can't tell them their path
	cmd.Env = append(os.Environ(), "TEST_BINARY="+binary)
	out, _ := cmd.CombinedOutput()
	return string(out), cmd.ProcessState.ExitCode()
}

// expectRun checks a script's output. FILE stands for the script's path, LAST
// for the number of its last line.
func expectRun(t *testing.T, script, want string, wantCode int, args ...string) {
	t.Helper()
	folder := t.TempDir()
	out, code := runScript(t, folder, script, args...)
	out = strings.ReplaceAll(out, filepath.Join(folder, "test.gos"), "FILE")
	last := 1 + strings.Count(strings.TrimRight(script, "\n"), "\n")
	want = strings.ReplaceAll(want, "LAST", fmt.Sprint(last))
	if runtime.GOOS == "windows" {
		want = strings.NewReplacer("$PATH", "%PATH%", "no such file or directory", "The system cannot find the file specified.").Replace(want)
	}
	if out != want || code != wantCode {
		t.Errorf("got exit code %d and\n%s\nwant %d and\n%s", code, out, wantCode, want)
	}
}

func TestDirectStyle(t *testing.T) {
	expectRun(t, `#!/usr/bin/env gos
import "strconv"

if false { show(limit) }
var limit = "no code runs here"
type pair struct{ a, b int }
func (p pair) sum() int { return p.a + p.b }

count := 1
show("first")
count = 5
copied := count
for i := range 2 { count += i }

first, err := strconv.Atoi("12")
second, err := strconv.Atoi("x") // err again
_, third := 0, 3

func show(text string) { fmt.Println(text, count, label) }
const label = "L"
var later = func() string { show("in order"); return "later" }()
fmt.Println(copied, first, second, third, err != nil, later); show("last")
if pair := (pair{1, 2}); pair.sum() == 3 {
	fmt.Println("if")
} else {
	fmt.Println("else")
}
func() { defer fmt.Println("deferred"); return }()
fmt.Println(os.Args[1:], flag.NArg()) // end`,
		"first 1 L\nin order 6 L\n5 12 0 3 true later\nlast 6 L\nif\ndeferred\n[x y] 0\n", 0, "x", "y")
}

func TestDirectStyleErrors(t *testing.T) {
	for _, test := range []struct{ script, want string }{
		{"a := 1\na := 2", "a.gos:2: no new variables"},
		{"f()\nif true {\n\treturn\n}", "a.gos:3: return only works"},
		{"f()\n\ndefer f()", "a.gos:3: defer only works"},
		{"f()\n\nfoo(", "a.gos:3"},
		{"g()\nfunc g() { h() }\nfunc h() { println(v) }\nv := f()", "a.gos:1: this uses v, which is only set on line 4"},
		{"func main() {}\nf()", "a.gos:2"},
	} {
		_, err := prepareProgram("a.gos", []byte(test.script))
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%q: want %s, got %v", test.script, test.want, err)
		}
	}
}

func TestSamplesBuild(t *testing.T) {
	samples, _ := filepath.Glob("samples/*/*.gos")
	if len(samples) == 0 {
		t.Fatal("no samples")
	}
	for _, sample := range samples {
		data, err := os.ReadFile(sample)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := buildScript(t.TempDir(), sample, data); err != nil {
			t.Errorf("%s: %v", sample, err)
		}
	}
}

func TestFullGoProgram(t *testing.T) {
	out, code := runScript(t, t.TempDir(), `#!/usr/bin/env gos
package main

import "fmt"

func main() {
	fmt.Println([]int{1, 2}, strings.ToUpper("a = [b]"))
	os.Exit(7)
}`)
	if out != "[1 2] A = [B]\n" || code != 7 {
		t.Errorf("got %q, exit code %d", out, code)
	}
}

func TestFlow(t *testing.T) {
	out, _ := runScript(t, t.TempDir(), `func main() {
	gos.Flow.RunParallel(()=>{
		// a chain inside a parallel block waits only for itself
		gos.Flow.RunParallel(()=>{ fmt.Print("a") }).OnDone(()=>{ fmt.Print("b") })
	}).OnDone(()=>{ fmt.Print("c") })

	// no OnDone: still finishes
	gos.Flow.RunParallel(()=>{
		time.Sleep(100 * time.Millisecond)
		fmt.Print("d")
	})
}`)
	if out != "abcd" {
		t.Errorf("got %q", out)
	}
}

// childScript starts scripts that run themselves as the command, so the tests
// need no system tool.
const childScript = `#!/usr/bin/env gos
switch gos.GetArgs(1) {
case "args":
	fmt.Printf("%q\n", os.Args[2:])
	os.Exit(0)
case "fail":
	fmt.Println("output")
	os.Exit(3)
case "write":
	fmt.Println("one\ntwo")
	os.Exit(0)
case "upper":
	data, _ := io.ReadAll(os.Stdin)
	fmt.Print(strings.ToUpper(string(data)))
	os.Exit(0)
case "ignore":
	os.Exit(0)
case "lines":
	fmt.Print("  a\r\n\r\nb \r\n\n\n")
	os.Exit(0)
case "endless":
	for { if _, err := fmt.Println("y"); err != nil { os.Exit(4) } }
}
binary := os.Getenv("TEST_BINARY")
self := "'" + binary + "' "
`

func TestExec(t *testing.T) {
	expectRun(t, childScript+`
fmt.Println(gos.Exec.Run(self + "args 'a b' \"c \\\" d\" e", "f  'g"))
fmt.Println(gos.Exec.RunIgnoreErr(self + "fail"))
failed := gos.Exec.RunCatchErr(self + "fail")
fmt.Printf("%q %d %v\n", failed.Output, failed.ExitCode, failed.Err)
fmt.Println(gos.Exec.RunCatchErr("").Err)
fmt.Println(gos.Exec.RunCatchErr("a 'b").Err)
fmt.Printf("%q\n", gos.Exec.Run(self + "lines")) // only the newlines at the end go
gos.Exec.Interactive(self + "write")
`, `["a b" "c \" d" "e" "f  'g"]
output
"output" 3 exit status 3
no command given
missing closing quote in command: a 'b
"  a\r\n\r\nb "
one
two
`, 0)
}

func TestRunStopsTheScript(t *testing.T) {
	// the failing line is 2 lines after childScript
	line := strings.Count(childScript, "\n") + 2
	for _, call := range []string{
		`gos.Exec.Run(self, "fail")`,
		`gos.Exec.Pipe(self, "fail").Pipe(self, "upper").Run()`,
		`gos.ForEach([1], (n int)=>{ gos.Exec.Run(self, "fail") })`,
	} {
		out, code := runScript(t, t.TempDir(), childScript+"\n"+call+"\nfmt.Println(`went on`)")
		if code != 3 || !strings.Contains(out, fmt.Sprintf("test.gos:%d: ", line)) ||
			!strings.Contains(out, "exit status 3") || strings.Contains(out, "went on") {
			t.Errorf("%s: exit code %d, output\n%s", call, code, out)
		}
	}
}

func TestPipe(t *testing.T) {
	expectRun(t, childScript+`
upper := gos.Exec.Pipe(self + "write").Pipe(self + "upper")
fmt.Println(upper.Run())
upper.ToFile("out.txt")
upper.AppendToFile("out.txt")
fmt.Println(gos.File.Lines("out.txt"))

early := gos.Exec.Pipe(self + "endless").Pipe(self + "ignore").RunCatchErr()
fmt.Println(early.Err == nil || early.ExitCode == 4)
missing := gos.Exec.Pipe(self + "endless").Pipe("no-such-command-here").RunCatchErr()
fmt.Println(missing.Err != nil)
`, "ONE\nTWO\n[ONE TWO ONE TWO]\ntrue\ntrue\n", 0)
}

func TestFileAndJSON(t *testing.T) {
	expectRun(t, `
fmt.Println(gos.File.Exists("a.json"))
gos.File.Write("a.json", gos.JSON.Format({"big": 9007199254740993, "users": [{"name": "Ana", "ok": true}]}))
data := gos.JSON.Parse(gos.File.Read("a.json"))
fmt.Println(gos.File.Find("*.json"), data.Get("big").Int(), data.Get("users", 0, "name"), data.Has("users", 1))
for _, user := range data.Get("users").List() { fmt.Println(user, user.Get("ok").Bool()) }

type users struct { Users []struct{ Name string } }
var typed users
gos.JSON.ParseInto(gos.File.Read("a.json"), &typed)
fmt.Println(typed.Users[0].Name)
gos.File.Append("b.txt", "1\n")
gos.File.Append("b.txt", "2")
fmt.Println(gos.File.Lines("b.txt"))
data.Get("users", 0, "age")`,
		`false
[a.json] 9007199254740993 Ana false
{"name":"Ana","ok":true} true
Ana
[1 2]
FILE:15: the JSON has nothing at [users 0 age]
`, 1)
}

func TestJSONKeepsOrder(t *testing.T) {
	expectRun(t, `
config := gos.JSON.Parse(`+"`"+`{"z": 1.50, "a": {"y": "<&>", "b": [1, 2]}, "m": null}`+"`"+`)
config.Set("z", 2)
config.Get("a").Set("new", {"k": 1})
config.Get("a", "new").Set("j", config.Get("z"))
config.Get("a", "b").Set(1, "two")
fmt.Println(gos.JSON.Format(config))
fmt.Println(gos.JSON.Format({"in": config.Get("a")}), config.Get("a"))
fmt.Println(gos.JSON.Parse("1.50"), gos.JSON.Parse("{}"), gos.JSON.Parse("[]"))
config.Get("z").Set("x", 1)`,
		`{
  "z": 2,
  "a": {
    "y": "<&>",
    "b": [
      1,
      "two"
    ],
    "new": {
      "k": 1,
      "j": 2
    }
  },
  "m": null
}
{
  "in": {
    "y": "<&>",
    "b": [
      1,
      "two"
    ],
    "new": {
      "k": 1,
      "j": 2
    }
  }
} {"y":"<&>","b":[1,"two"],"new":{"k":1,"j":2}}
1.50 {} []
FILE:10: the JSON value isn't an object: 2
`, 1)

	for script, want := range map[string]string{
		`gos.JSON.Parse("[1] 2")`:           "after top-level value",
		`gos.JSON.Parse("{\"a\": ")`:        "unexpected end",
		`gos.JSON.Parse("[1]").Set(1, 2)`:   "the JSON has nothing at [1]",
		`gos.JSON.Parse("[1]").Set("a", 2)`: "isn't an object",
		`gos.JSON.Parse("[1]").Set(1.5, 2)`: "not by 1.5",
		`gos.JSON.Parse("{}").Set(0, "a")`:  "isn't a list",
	} {
		if out, code := runScript(t, t.TempDir(), script); !strings.Contains(out, "test.gos:1: ") || !strings.Contains(out, want) || code != 1 {
			t.Errorf("%s: exit code %d, output\n%s", script, code, out)
		}
	}
}

func TestCountBy(t *testing.T) {
	expectRun(t, `
counts := gos.CountBy(["b x", "a x", "c x", "a y", "", "c z"], (line string) string =>{
	return strings.Split(line, " ")[0]
})
for _, found := range counts.Top(3) { fmt.Println(found.Count, found.Name) }
fmt.Println(len(counts.Top(99)), len(counts.Top(0)), len(counts))
fmt.Println(gos.CountBy([1, 2, 3], (n int) bool =>{ return n > 1 }))`, `2 a
2 c
1 b
4 0 4
[{true 2} {false 1}]
`, 0)
}

func TestHTTP(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/missing" {
			http.Error(w, "gone", 404)
			return
		}
		body, _ := io.ReadAll(r.Body)
		fmt.Fprintf(w, "%s %s", r.Method, body)
	}))
	defer server.Close()

	out, code := runScript(t, t.TempDir(), `url := gos.GetArgs(1)
fmt.Println(gos.HTTP.Get(url))
fmt.Println(gos.HTTP.Post(url, "text/plain", "hi"))
missing := gos.HTTP.GetCatchErr(url + "/missing")
fmt.Print(missing.StatusCode, missing.Err != nil, missing.Body)
fmt.Println(gos.HTTP.PostCatchErr(url, "text/plain", "ho"))
nobody := gos.HTTP.GetCatchErr("http://127.0.0.1:1")
fmt.Println(nobody.StatusCode, nobody.Err != nil)
gos.HTTP.Get(url + "/missing")`, server.URL)
	if !strings.HasPrefix(out, "GET \nPOST hi\n404 truegone\n{POST ho 200 <nil>}\n0 true\n") || !strings.Contains(out, "test.gos:9: GET ") ||
		!strings.Contains(out, "404 Not Found\ngone") || code != 1 {
		t.Errorf("exit code %d, output\n%s", code, out)
	}
}

// moduleProxy serves example.com/greet v1.0.0 and v1.1.0 from a folder, so
// the test needs no network.
func moduleProxy(t *testing.T) {
	t.Helper()
	folder := t.TempDir()
	versions := filepath.Join(folder, "example.com", "greet", "@v")
	if err := os.MkdirAll(versions, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(name string, data string) {
		if err := os.WriteFile(filepath.Join(versions, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("list", "v1.0.0\nv1.1.0\n")
	for _, version := range []string{"v1.0.0", "v1.1.0"} {
		const goMod = "module example.com/greet\n"
		var zipped bytes.Buffer
		archive := zip.NewWriter(&zipped)
		for name, data := range map[string]string{
			"go.mod":          goMod,
			"greet.go":        "package greet\n\nconst Version = \"" + version + "\"\n",
			"loud/strings.go": "package strings\n\nconst Loud = \"HELLO\"\n",
		} {
			file, err := archive.Create("example.com/greet@" + version + "/" + name)
			if err != nil {
				t.Fatal(err)
			}
			io.WriteString(file, data)
		}
		archive.Close()
		write(version+".mod", goMod)
		write(version+".info", `{"Version": "`+version+`"}`)
		write(version+".zip", zipped.String())
	}

	t.Setenv("GOPROXY", "file:///"+strings.TrimPrefix(filepath.ToSlash(folder), "/"))
	t.Setenv("GOSUMDB", "off")
	t.Setenv("GOMODCACHE", t.TempDir())
	t.Setenv("GOFLAGS", "-modcacherw")
}

func TestThirdPartyImports(t *testing.T) {
	moduleProxy(t)
	expectRun(t, `
import "example.com/greet"
import loud "example.com/greet/loud"
fmt.Println(greet.Version, loud.Loud, strings.ToUpper("std"))`, "v1.1.0 HELLO STD\n", 0)
	expectRun(t, `
import "example.com/greet@v1.0.0"
import loud "example.com/greet/loud@v1.0.0"
fmt.Println(greet.Version, loud.Loud)`, "v1.0.0 HELLO\n", 0)
	expectRun(t, `package main

import (
	"fmt"
	"example.com/greet@v1.0.0" // pinned
)

func main() { fmt.Println(greet.Version) }`, "v1.0.0\n", 0)

	for script, want := range map[string]string{
		`import "example.com/greet@v9.0.0"
fmt.Println(greet.Version)`: "v9.0.0",
		`import "example.com/greet@v1.0.0"
fmt.Println(greet.Nope)`: "test.gos:2: undefined: greet.Nope",
		`import "example.com/other"
fmt.Println(other.Name)`: "example.com/other",
	} {
		err := checkScript(t.TempDir(), filepath.Join(t.TempDir(), "test.gos"), []byte(script))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got error %v, want %q", script, err, want)
		}
	}
}

func TestWithoutGo(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	_, err := buildScript(t.TempDir(), "test.gos", []byte(`gos.Terminal.Println(1)`))
	if err == nil || !strings.Contains(err.Error(), "https://go.dev/dl") {
		t.Errorf("got error %v", err)
	}
}

func TestForEachRunsInParallel(t *testing.T) {
	expectRun(t, `
var both sync.WaitGroup
both.Add(2)
gos.ForEach(["a", "b"], (name string)=>{ both.Done(); both.Wait() }) // hangs one at a time
var total atomic.Int64
gos.ForEach(make([]int, 1000), (n int)=>{ total.Add(1) })
fmt.Println(total.Load())`, "1000\n", 0)
}

func TestBuildStandalone(t *testing.T) {
	folder := t.TempDir()
	script := filepath.Join(folder, "tool.gos")
	os.WriteFile(script, []byte(`gos.Terminal.Println("arg", gos.GetArgs(1))`), 0600)

	output, err := buildStandalone(t.TempDir(), script, filepath.Join(folder, "tool.bin"), "")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(output, "x")
	cmd.Env = []string{} // no PATH, so no Go
	if out, err := cmd.CombinedOutput(); string(out) != "arg x\n" || err != nil {
		t.Errorf("got %q, %v", out, err)
	}

	if _, err := buildStandalone(t.TempDir(), script, script, ""); err == nil {
		t.Error("replaced the script")
	}
}

// gos build keeps its own -s -w and adds the -ldflags it is given, from
// GOFLAGS and from its command line.
func TestBuildLinkerFlags(t *testing.T) {
	folder := t.TempDir()
	script := filepath.Join(folder, "tool.gos")
	os.WriteFile(script, []byte("var a, b = \"-\", \"-\"\n\nfunc main() { fmt.Println(a, b) }"), 0600)

	t.Setenv("GOFLAGS", "-modcacherw -ldflags=-X=main.a=fromGOFLAGS")
	linkerFlags, rest := buildOptions([]string{"-ldflags", "-X 'main.b=from option'", script, filepath.Join(folder, "tool.bin")})
	if len(rest) != 2 {
		t.Fatalf("arguments left: %q", rest)
	}
	output, err := buildStandalone(t.TempDir(), rest[0], rest[1], linkerFlags)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(output).CombinedOutput(); string(out) != "fromGOFLAGS from option\n" || err != nil {
		t.Errorf("got %q, %v", out, err)
	}
	if out, _ := exec.Command("go", "tool", "nm", output).CombinedOutput(); !strings.Contains(string(out), "no symbols") {
		t.Errorf("-s is lost: %.200s", out)
	}

	// a windowed Windows program, built from Linux as well
	t.Setenv("GOFLAGS", "")
	t.Setenv("GOOS", "windows")
	t.Setenv("GOARCH", "amd64")
	output, err = buildStandalone(t.TempDir(), script, filepath.Join(folder, "tool.exe"), "-H=windowsgui")
	if err != nil {
		t.Fatal(err)
	}
	program, err := pe.Open(output)
	if err != nil {
		t.Fatal(err)
	}
	defer program.Close()
	if header, ok := program.OptionalHeader.(*pe.OptionalHeader64); !ok || header.Subsystem != pe.IMAGE_SUBSYSTEM_WINDOWS_GUI {
		t.Errorf("not a windowed program: %#v", program.OptionalHeader)
	}

	for _, args := range [][]string{{"-ldflags=-H=windowsgui", "a.gos"}, {"--ldflags=-H=windowsgui", "a.gos", "b"}} {
		if flags, rest := buildOptions(args); flags != "-H=windowsgui" || rest[0] != "a.gos" {
			t.Errorf("%q: got %q, %q", args, flags, rest)
		}
	}
}

func TestCheck(t *testing.T) {
	cache := t.TempDir()
	if err := checkScript(cache, "/a.gos", []byte(`gos.Terminal.Println("ran")`)); err != nil {
		t.Error(err)
	}
	err := checkScript(cache, "/a.gos", []byte("one()\n\ntwo()"))
	if err == nil || !strings.Contains(err.Error(), "a.gos:1: undefined: one") || !strings.Contains(err.Error(), "a.gos:3: undefined: two") {
		t.Errorf("got %v", err)
	}
	if left, _ := os.ReadDir(cache); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

func TestErrorsPointAtTheScript(t *testing.T) {
	name := filepath.Join(t.TempDir(), "bad.gos")
	for _, test := range []struct{ script, want string }{
		{"#!/usr/bin/env gos\nfunc main() {\n\tvar a = [\n\t\t1,\n\t]\n\tnope(a)\n}", name + ":6"},
		{"#!/usr/bin/env gos\nfunc main() {\n\tvar 1\n}", name + ":3"},
	} {
		cache := t.TempDir()
		_, err := buildScript(cache, name, []byte(test.script))
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("want %s, got %v", test.want, err)
		}
		if left, _ := os.ReadDir(cache); len(left) != 0 {
			t.Errorf("left behind: %v", left)
		}
	}
}

func TestCache(t *testing.T) {
	cache := t.TempDir()
	build := func(script string) string {
		binary, err := buildScript(cache, "a.gos", []byte(script))
		if err != nil {
			t.Fatal(err)
		}
		return binary
	}
	first := build(`func main() {}`)
	before, _ := os.Stat(first)
	if build(`func main() {}`) != first {
		t.Error("the same script got another binary")
	}
	if after, _ := os.Stat(first); !os.SameFile(before, after) {
		t.Error("the same script was rebuilt")
	}
	if build(`func main() { println() }`) == first {
		t.Error("a changed script got the old binary")
	}
	if entries, _ := os.ReadDir(cache); len(entries) != 2 {
		t.Errorf("want 2 cached scripts, got %v", entries)
	}
}

// The editor's completion list is written by hand: it must name everything
// the framework offers.
func TestEditorCompletions(t *testing.T) {
	data, err := os.ReadFile("editors/vscode/completions.json")
	if err != nil {
		t.Fatal(err)
	}
	var completions map[string]map[string]string
	if err := json.Unmarshal(data, &completions); err != nil {
		t.Fatal(err)
	}

	expect := func(group string, names []string) {
		slices.Sort(names)
		listed := slices.Sorted(maps.Keys(completions[group]))
		if !slices.Equal(names, listed) {
			t.Errorf("%s: the framework has %v, the editor lists %v", group, names, listed)
		}
	}
	exported := func(folder string) []string {
		var names []string
		for name := range declaredNames("_framework/" + folder) {
			if token.IsExported(name) {
				names = append(names, name)
			}
		}
		return names
	}
	expect("gos", exported("gos"))

	for group, source := range map[string][2]string{
		"gos.Exec":     {"execute/execute.go", "Execute"},
		"gos.File":     {"file/file.go", "File"},
		"gos.Flow":     {"flow/flow.go", "Flow"},
		"gos.HTTP":     {"web/web.go", "HTTP"},
		"gos.JSON":     {"jsondata/jsondata.go", "JSON"},
		"gos.Terminal": {"terminal/terminal.go", "Terminal"},
	} {
		file, err := parser.ParseFile(token.NewFileSet(), "_framework/gos/"+source[0], nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		methods := file.Scope.Lookup(source[1]).Decl.(*ast.TypeSpec).Type.(*ast.InterfaceType).Methods
		for _, method := range methods.List {
			names = append(names, method.Names[0].Name)
		}
		expect(group, names)
	}
}

func TestLocalModuleImports(t *testing.T) {
	folder := t.TempDir()
	write := func(file, text string) {
		t.Helper()
		path := filepath.Join(folder, file)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("tools/go.mod", "module example.com/tools // shared\n\ngo 1.24\n")
	write("tools/vm/vm.go", "package vm\n\nconst Name = \"one\"\n")
	script := filepath.Join(folder, "scripts/test.gos")
	write("scripts/test.gos", "")
	source := []byte(`import "example.com/tools/vm@../tools"
fmt.Println(vm.Name)`)
	cache := t.TempDir()
	run := func() string {
		t.Helper()
		binary, err := buildScript(cache, script, source)
		if err != nil {
			t.Fatal(err)
		}
		out, err := exec.Command(binary).CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		return string(out)
	}
	if got := run(); got != "one\n" {
		t.Fatalf("got %q", got)
	}
	// a change in the module builds the script again
	write("tools/vm/vm.go", "package vm\n\nconst Name = \"two\"\n")
	if got := run(); got != "two\n" {
		t.Fatalf("after the module changed, got %q", got)
	}

	for source, want := range map[string]string{
		`import "example.com/other/vm@../tools"
fmt.Println(vm.Name)`: "the module in",
		`import "example.com/tools/vm@../nowhere"
fmt.Println(vm.Name)`: "nowhere",
	} {
		if _, err := buildScript(t.TempDir(), script, []byte(source)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got error %v, want %q", source, err, want)
		}
	}
}

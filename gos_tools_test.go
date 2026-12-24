package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"crypto/sha512"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

// writeFiles writes files into a new folder.
func writeFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	folder := t.TempDir()
	for name, text := range files {
		path := filepath.Join(folder, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return folder
}

// expectParts runs a script and looks for parts of its output, in any order.
func expectParts(t *testing.T, script string, wantCode int, parts ...string) {
	t.Helper()
	out, code := runScript(t, t.TempDir(), script)
	if code != wantCode {
		t.Errorf("exit code %d, want %d", code, wantCode)
	}
	for _, part := range parts {
		if !strings.Contains(out, part) {
			t.Errorf("no %q in\n%s", part, out)
		}
	}
}

func TestWorkspaceImports(t *testing.T) {
	t.Setenv("GOPROXY", "off")
	folder := writeFiles(t, map[string]string{
		"work/go.work":                "go 1.24\n\nuse (\n\t./app\n\t./deep\n\t./unused\n)\n\nreplace example.com/old v1.0.0 => ./renamed\n",
		"work/app/go.mod":             "module example.com/app\n\ngo 1.24\n\nrequire (\n\texample.com/deep v0.0.6\n\texample.com/old v1.0.0\n)\n",
		"work/app/app.go":             "package app\n\nimport (\n\t\"example.com/deep\"\n\t\"example.com/old\"\n)\n\nvar Name = deep.Name + old.Name\n",
		"work/app/app_test.go":        "package app\n\nimport _ \"example.com/nowhere\"\n",
		"work/deep/go.mod":            "module example.com/deep\n\ngo 1.24\n",
		"work/deep/deep.go":           "package deep\n\nconst Name = \"deep\"\n",
		"work/unused/go.mod":          "module example.com/unused\n\ngo 1.24\n",
		"work/unused/unused.go":       "package unused\n",
		"work/renamed/go.mod":         "module example.com/old\n\ngo 1.24\n",
		"work/renamed/old.go":         "package old\n\nconst Name = \" old\"\n",
		"scripts/test.gos":            "",
		"work/deep/inner/go.mod":      "module example.com/deep/inner\n",
		"work/deep/inner/ignored.txt": "1",
	})
	script := filepath.Join(folder, "scripts/test.gos")
	cache := t.TempDir()
	build := func(source string) string {
		t.Helper()
		binary, err := buildScript(cache, script, []byte(source))
		if err != nil {
			t.Fatal(err)
		}
		return binary
	}
	expect := func(source, want string) string {
		t.Helper()
		binary := build(source)
		if out, err := exec.Command(binary).CombinedOutput(); string(out) != want || err != nil {
			t.Errorf("got %q, %v, want %q", out, err, want)
		}
		return binary
	}
	change := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(folder, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}

	const source = "//gos:work ../work/go.work\nimport \"example.com/app@../work/app\"\nfmt.Println(app.Name)"
	first := expect(source, "deep old\n")
	expect("//gos:work ../work\nimport \"example.com/app\"\nfmt.Println(app.Name)", "deep old\n")

	// what the script doesn't build with doesn't count
	change("work/unused/unused.go", "package unused\n\nconst New = 1\n")
	change("work/app/app_test.go", "package app\n")
	change("work/deep/inner/ignored.txt", "2")
	if build(source) != first {
		t.Error("built again for a change that doesn't matter")
	}
	// a module that only another module imports does
	change("work/deep/deep.go", "package deep\n\nconst Name = \"deeper\"\n")
	expect(source, "deeper old\n")
	change("work/renamed/old.go", "package old\n\nconst Name = \" older\"\n")
	expect(source, "deeper older\n")

	if err := checkScript(cache, script, []byte(source)); err != nil {
		t.Error(err)
	}
	_, err := buildScript(cache, script, []byte("import \"example.com/app@../work/app\"\nfmt.Println(app.Name)"))
	if err == nil || !strings.Contains(err.Error(), "//gos:work "+filepath.Join(folder, "work", "go.work")) {
		t.Errorf("no hint in: %v", err)
	}
	_, err = buildScript(cache, script, []byte("//gos:work ../nowhere\nfmt.Println(1)"))
	if err == nil || !strings.Contains(err.Error(), "nowhere") {
		t.Errorf("got %v", err)
	}

	t.Setenv("HOME", folder)
	t.Setenv("USERPROFILE", folder)
	expect("//gos:work ~/work/go.work\nimport \"example.com/deep@~/work/deep\"\nfmt.Println(deep.Name)", "deeper\n")
}

func TestEmbed(t *testing.T) {
	t.Parallel()
	folder := writeFiles(t, map[string]string{
		"test.gos":             "",
		"hello.txt":            "hello",
		"gos/a b.txt":          "spaces",
		"templates/x/one.tmpl": "one",
		"templates/.hidden":    "h",
		"tool.go":              "package main",
	})
	script := filepath.Join(folder, "test.gos")
	cache := t.TempDir()
	run := func(source string) string {
		t.Helper()
		binary, err := buildScript(cache, script, []byte(source))
		if err != nil {
			t.Fatal(err)
		}
		out, _ := exec.Command(binary).CombinedOutput()
		return string(out)
	}
	const source = `//go:embed hello.txt
var hello string

//go:embed templates/* "gos/a b.txt"
var files embed.FS

one, _ := files.ReadFile("templates/x/one.tmpl")
two, _ := files.ReadFile("gos/a b.txt")
gos.Terminal.Println(hello, string(one), string(two))`
	if got := run(source); got != "hello one spaces\n" {
		t.Errorf("got %q", got)
	}
	os.WriteFile(filepath.Join(folder, "hello.txt"), []byte("changed"), 0600)
	if got := run(source); got != "changed one spaces\n" {
		t.Errorf("after a change, got %q", got)
	}
	if got := run("//go:embed hello.txt\nvar hello string\nfunc main() { fmt.Println(hello) }"); got != "changed\n" {
		t.Errorf("got %q", got)
	}
	for pattern, want := range map[string]string{"nothing.txt": "no matching files", "tool.go": "can't take tool.go", "../x": "invalid pattern"} {
		_, err := buildScript(cache, script, []byte("//go:embed "+pattern+"\nvar x string\nfmt.Println(x)"))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v", pattern, err)
		}
	}
}

func TestScriptTests(t *testing.T) {
	t.Parallel()
	folder := writeFiles(t, map[string]string{
		"tool.gos":      "var config = {\"a\": 1}\nfunc double(n int) int { return 2 * n }\nfunc main() { gos.Terminal.Println(\"main ran\", config) }",
		"tool_test.gos": "func TestDouble(t *testing.T) {\n\tif double(2) != 4 || len(config) != 1 || !gos.File.Exists(\"data.txt\") { t.Error(\"wrong\") }\n}\n\nfunc TestFails(t *testing.T) {\n\tos.WriteFile(\"temp\", []byte(gos.File.Temp()), 0600)\n\tt.Error(\"as it should\")\n}",
		"data.txt":      "",
		"direct.gos":    "fmt.Println(1)", "direct_test.gos": "func TestX(t *testing.T) {}",
		"stop.gos": "func main() {}", "stop_test.gos": "func TestStop(t *testing.T) {\n\tgos.File.Read(\"nowhere\")\n}",
	})
	gos := filepath.Join(folder, "gos-under-test.exe")
	if out, err := exec.Command("go", "build", "-o", gos, ".").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	run := func(args ...string) (string, int) {
		cmd := exec.Command(gos, append([]string{"test"}, args...)...)
		out, _ := cmd.CombinedOutput()
		return string(out), cmd.ProcessState.ExitCode()
	}
	tool := filepath.Join(folder, "tool.gos")
	if out, code := run(tool, "-run", "Double", "-v"); code != 0 || !strings.Contains(out, "--- PASS: TestDouble") {
		t.Errorf("exit code %d\n%s", code, out)
	}
	out, code := run(tool)
	if code != 1 || !strings.Contains(out, "tool_test.gos:7: as it should") || strings.Contains(out, "main ran") {
		t.Errorf("exit code %d\n%s", code, out)
	}
	temp, _ := os.ReadFile(filepath.Join(folder, "temp"))
	if _, err := os.Stat(string(temp)); len(temp) == 0 || err == nil {
		t.Errorf("%q was not removed", temp)
	}
	if out, code := run(filepath.Join(folder, "direct.gos")); code != 1 || !strings.Contains(out, "needs a script with a func main") {
		t.Errorf("exit code %d\n%s", code, out)
	}
	if out, code := run(filepath.Join(folder, "stop.gos")); code != 1 || !strings.Contains(out, "stop_test.gos:2: ") {
		t.Errorf("exit code %d\n%s", code, out)
	}
}

// toolScript is childScript with more commands to run.
const toolScript = `switch gos.GetArgs(1) {
case "both":
	fmt.Println("out")
	fmt.Fprintln(os.Stderr, "err")
	os.Exit(3)
case "env":
	folder, _ := os.Getwd()
	fmt.Println(filepath.Base(folder), os.Getenv("A"), os.Getenv("B"), os.Getenv("SECRET"), os.Getenv("PATH") != "")
	os.Exit(0)
case "cat":
	io.Copy(os.Stdout, os.Stdin)
	os.Exit(0)
case "sleep":
	fmt.Println("sleeping")
	time.Sleep(time.Minute)
	os.Exit(0)
case "tree":
	// a child that holds the output, as a server left behind would
	child := exec.Command(os.Getenv("TEST_BINARY"), "beat", os.Args[2])
	child.Stdout = os.Stdout
	child.Start()
	if gos.GetArgs(3) == "leave" { for !gos.File.Exists(os.Args[2]) { time.Sleep(10 * time.Millisecond) }; os.Exit(0) }
	child.Wait()
	os.Exit(0)
case "beat":
	for range 3000 { if gos.File.Exists("stop") { break }; gos.File.Append(os.Args[2], "."); time.Sleep(10 * time.Millisecond) }
	os.Exit(0)
case "echo":
	input := bufio.NewScanner(os.Stdin)
	for input.Scan() { fmt.Println("got", input.Text()) }
	os.Exit(0)
}
self := "'" + os.Getenv("TEST_BINARY") + "' "
beats := (path string) bool =>{
	// still written to?
	time.Sleep(200 * time.Millisecond)
	before := len(gos.File.Read(path))
	time.Sleep(300 * time.Millisecond)
	return len(gos.File.Read(path)) != before
}
until := (path string)=>{ for !gos.File.Exists(path) { time.Sleep(10 * time.Millisecond) } }
`

func TestExecOptions(t *testing.T) {
	t.Parallel()
	expectRun(t, toolScript+`
gos.File.MkdirAll("sub/deep")
os.Setenv("SECRET", "s")
how := gos.Exec.In("sub/deep").Env("A=1", "B=2")
fmt.Println(how.Run(self + "env"))
fmt.Println(how.Env("A=3").Clean().Run(self + "env"))
fmt.Println(how.Run(self + "env"))
result := gos.Exec.RunCatchErr(self + "both")
fmt.Printf("%q %q %d %d\n", result.Stdout, result.Stderr, len(result.Output), result.ExitCode)
fmt.Println(gos.Exec.Stdin("typed").Run(self + "cat"))
fmt.Println(gos.Exec.Tee("log").RunIgnoreErr(self + "both"))
fmt.Printf("%q\n", gos.File.Read("log")) // the file keeps every byte
fmt.Println(gos.Exec.In("sub").Env("A=9").Pipe(self + "env").Pipe(self + "cat").Run())
fmt.Println(gos.Exec.Stdin("piped").Pipe(self + "cat").Pipe(self + "cat").Run())
fmt.Println(gos.Exec.Env("PATH=" + gos.File.Temp()).RunCatchErr("go version").Err)
fmt.Println(gos.Exec.In("nowhere").RunCatchErr(self + "env").Err != nil)
gos.Exec.Stdin("shown\n").Tee("log").Interactive(self + "cat")
fmt.Print(gos.File.Read("log"))`, `deep 1 2 s true
deep 3 2  true
deep 1 2 s true
"out" "err" 7 3
typed
out
err
"out\nerr\n"
sub 9  s true
piped
exec: "go": executable file not found in $PATH
true
shown
shown
`, 0)
}

func TestExecTimeout(t *testing.T) {
	t.Parallel()
	expectParts(t, toolScript+`
start := time.Now()
result := gos.Exec.Timeout(500 * time.Millisecond).RunCatchErr(self + "sleep")
fmt.Println("A", result.Err, errors.Is(result.Err, gos.ErrTimeout), result.ExitCode, result.Stdout)
piped := gos.Exec.Timeout(500 * time.Millisecond).Pipe(self + "sleep").Pipe(self + "cat").RunCatchErr()
fmt.Println("B", errors.Is(piped.Err, gos.ErrTimeout))
grouped := gos.Exec.Group().Timeout(time.Second).RunCatchErr(self + "tree beats")
fmt.Println("C", errors.Is(grouped.Err, gos.ErrTimeout), beats("beats"))
fmt.Println("D", gos.Exec.Timeout(time.Minute).Run(self + "env") != "", time.Since(start) < 20 * time.Second)
gos.Exec.Timeout(500 * time.Millisecond).Run(self + "sleep")`, 1,
		"A timed out after 500ms true -1 sleeping", "B true", "C true false", "D true true", "test.gos:", "sleep: timed out after 500ms")
}

func TestProcess(t *testing.T) {
	t.Parallel()
	expectRun(t, toolScript+`
p := gos.Exec.Tee("log").Start(self + "echo")
p.Write("one")
p.Write("two")
for line := range p.Lines() {
	fmt.Println(line)
	if line == "got one" { break }
}
fmt.Println(<-p.Lines(), p.Pid > 0, p.Running(), p.Wait(50 * time.Millisecond).Err)
p.Write("three")
p.CloseInput()
result := p.Wait()
fmt.Printf("%q %d %v %v %q\n", result.Stdout, result.ExitCode, result.Err, p.Running(), gos.File.Read("log"))
fmt.Println(<-p.Lines())
_, more := <-p.Lines()
fmt.Println(more, p.WriteCatchErr("x") != nil)
p.Kill() // nothing left to kill

failed := gos.Exec.Stdin("x").Start(self + "both").Wait()
fmt.Printf("%q %q %d\n", failed.Stdout, failed.Stderr, failed.ExitCode)

slow := gos.Exec.Start(self + "sleep")
<-slow.Lines()
slow.Kill()
fmt.Println(slow.Wait(10 * time.Second).ExitCode != 0)

tree := gos.Exec.Group().Start(self + "tree beats")
until("beats")
tree.Kill()
tree.Wait()
fmt.Println(beats("beats"))
gos.ForEach(make([]int, 20), (n int)=>{
	short := gos.Exec.Start(self + "env")
	<-short.Lines()
	time.Sleep(time.Duration(rand.Intn(3)) * time.Millisecond)
	short.Kill()
	short.Wait()
})
gos.Exec.Start("no-such-command-here")`, `got one
got two true true timed out after 50ms
"got one\ngot two\ngot three" 0 <nil> false "got one\ngot two\ngot three\n"
got three
false true
"out" "err" 3
true
false
FILE:LAST: no-such-command-here: exec: "no-such-command-here": executable file not found in $PATH
`, 1)
}

func TestFilesForCommands(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no such files")
	}
	expectRun(t, `if gos.GetArgs(1) == "child" {
	data, _ := io.ReadAll(os.NewFile(3, "in"))
	fmt.Fprintf(os.NewFile(4, "out"), "read %s", data)
	os.Exit(0)
}
theirIn, in, _ := os.Pipe()
out, theirOut, _ := os.Pipe()
p := gos.Exec.Files(theirIn, theirOut).Start(os.Getenv("TEST_BINARY"), "child")
theirIn.Close()
theirOut.Close()
in.WriteString("hi")
in.Close()
data, _ := io.ReadAll(out)
fmt.Println(string(data), p.Wait().ExitCode)`, "read hi 0\n", 0)
}

func TestGroupEndsWithItsCommand(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no groups")
	}
	expectRun(t, toolScript+`
gos.Exec.Group().Run(self + "tree one leave")
fmt.Println(beats("one"))
gos.Exec.Start(self + "tree two leave").Wait()
fmt.Println(beats("two"))
gos.File.Write("stop", "") // that one goes on without the script
for beats("two") {}
gos.File.Remove("stop")
gos.Exec.Group().Start(self + "tree three")
until("three")
gos.File.Write("done", "")`, "false\ntrue\n", 0)
}

func TestEndings(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		end  string
		code int
	}{
		"end": {"", 0}, "exit": {"gos.Exit(5)", 5}, "failure": {`gos.File.Read("nowhere")`, 1},
		"parallel": {"gos.ForEach([1, 2, 3, 4], (n int)=>{ gos.Exit(6) })", 6},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			folder := t.TempDir()
			_, code := runScript(t, folder, toolScript+`
temp := gos.File.Temp()
gos.File.MkdirAll(temp + "/locked")
gos.File.Write(temp + "/locked/file", "x")
os.Chmod(temp + "/locked", 0500)
gos.Exec.Group().Start(self + "tree beats")
until("beats")
gos.File.Write("temp", temp)
`+test.end)
			if code != test.code {
				t.Errorf("exit code %d, want %d", code, test.code)
			}
			expectCleaned(t, folder)
		})
	}
	expectParts(t, `gos.Terminal.Eprintln("to stderr", 1)`, 0, "to stderr 1\n")
	out, code := runScript(t, t.TempDir(), "func main() {\n\tgos.File.Write(\"temp\", gos.File.Temp())\n\tpanic(\"boom\")\n}")
	if code != 2 || !strings.Contains(out, "boom") {
		t.Errorf("exit code %d\n%s", code, out)
	}
}

// expectCleaned checks that the temp folder that a script noted is gone, and
// that the commands of its group stopped writing.
func expectCleaned(t *testing.T, folder string) {
	t.Helper()
	temp, err := os.ReadFile(filepath.Join(folder, "temp"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(string(temp)); err == nil {
		t.Error("the temp folder is still there")
	}
	size := func() int64 {
		info, err := os.Stat(filepath.Join(folder, "beats"))
		if err != nil {
			t.Fatal(err)
		}
		return info.Size()
	}
	time.Sleep(200 * time.Millisecond)
	before := size()
	time.Sleep(300 * time.Millisecond)
	if size() != before {
		t.Error("a command of the group still runs")
	}
}

func TestInterrupt(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("a test can't press Ctrl-C there")
	}
	for name, test := range map[string]struct {
		before, last, want string
		code               int
	}{
		"plain":     {"", "time.Sleep(20 * time.Second)", "", -1},
		"functions": {"gos.OnInterrupt(()=>{ fmt.Print(`first `) })\ngos.OnInterrupt(()=>{ time.Sleep(300 * time.Millisecond); fmt.Print(`last `) })", "time.Sleep(20 * time.Second)", "last first ", -1},
		"exit":      {"gos.OnInterrupt(()=>{ gos.Exit(9) })", "time.Sleep(20 * time.Second)", "", 9},
		// the script's command ends first, the functions still run to their end
		"command": {"gos.OnInterrupt(()=>{ time.Sleep(300 * time.Millisecond); fmt.Print(`ran`) })", "gos.Exec.Run(`sh -c 'kill -TERM $PPID; exit 1'`)", "ran", -1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			folder := t.TempDir()
			script := filepath.Join(folder, "test.gos")
			binary, err := buildScript(t.TempDir(), script, []byte(toolScript+test.before+`
gos.File.Write("temp", gos.File.Temp())
gos.Exec.Group().Start(self + "tree beats")
until("beats")
gos.File.Write("ready", "")
`+test.last))
			if err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			cmd := exec.Command(binary)
			cmd.Dir = folder
			cmd.Env = append(os.Environ(), "TEST_BINARY="+binary)
			cmd.Stdout, cmd.Stderr = &out, &out
			cmd.WaitDelay = 5 * time.Second
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			for range 1000 {
				if _, err := os.Stat(filepath.Join(folder, "ready")); err == nil {
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
			if name != "command" {
				// not Ctrl-C: it is ignored in what a shell runs in the background
				cmd.Process.Signal(syscall.SIGTERM)
			}
			cmd.Wait()
			if out.String() != test.want || cmd.ProcessState.ExitCode() != test.code {
				t.Errorf("exit code %d, output %q", cmd.ProcessState.ExitCode(), out.String())
			}
			expectCleaned(t, folder)
		})
	}
}

func TestManageFiles(t *testing.T) {
	t.Parallel()
	expectRun(t, `
gos.File.MkdirAll("a/b/.git/c")
gos.File.MkdirAll("a/x")
for _, path := range ["a/1.go", "a/b/2.go", "a/b/.git/3.go", "a/b/.git/c/4.go", "a/x/5.txt"] { gos.File.Write(path, path) }
show := (paths []string)=>{ for i := range paths { paths[i] = filepath.ToSlash(paths[i]) }; fmt.Println(paths) }
show(gos.File.Find("**/*.go"))
show(gos.File.Find("a/**/*.go"))
show(gos.File.Find("a/**/b/*.go"))
show(gos.File.Find("a/*/**"))
show(gos.File.Find("nowhere/**/*.go"))
show(gos.File.Find("a/*.go"))
fmt.Println(len(gos.File.Find(filepath.Join(gos.File.Temp(), "**", "*"))))

os.Chmod("a/1.go", 0700)
gos.File.Copy("a/1.go", "copy")
info, _ := os.Stat("copy")
fmt.Println(gos.File.Read("copy"), info.Mode().Perm() == 0700 || runtime.GOOS == "windows")
gos.File.CopyDir("a", "new/a")
gos.File.Write("new/a/kept", "")
gos.File.CopyDir("a", "new/a")
show(gos.File.Find("new/**/*.*"))
gos.File.Move("new", "moved")
fmt.Println(gos.File.Exists("new"), gos.File.Exists("moved/a/kept"))
gos.File.Remove("copy")
gos.File.RemoveAll("moved")
gos.File.RemoveAll("moved")
fmt.Println(gos.File.Exists("copy"), gos.File.Exists("moved"))
count := 0
gos.File.Walk("a", (path string, entry fs.DirEntry) error =>{
	if entry.Name() == ".git" { return fs.SkipDir }
	count++
	return nil
})
fmt.Println(count)
gos.File.Walk("a", (path string, entry fs.DirEntry) error =>{ return errors.New("enough") })`,
		`[a/1.go a/b/2.go]
[a/1.go a/b/2.go]
[a/b/2.go]
[a/b/.git a/b/2.go a/x/5.txt]
[]
[a/1.go]
0
a/1.go true
[new/a/1.go new/a/b/.git new/a/b/2.go new/a/x/5.txt]
false true
false false
6
FILE:LAST: enough
`, 1)

	for script, want := range map[string]string{
		`gos.File.Write("a", "x"); gos.File.Copy("a", "./a")`:           "are the same file",
		`gos.File.MkdirAll("a"); gos.File.CopyDir("a", "a/b/c")`:        "into itself",
		`gos.File.MkdirAll("a"); gos.File.Copy("a", "b")`:               "use gos.File.CopyDir",
		`gos.File.Write("a", "x"); gos.File.Copy("a", gos.File.Temp())`: "name the file to copy to",
		`gos.File.Remove("nowhere")`:                                    "nowhere",
	} {
		expectParts(t, script, 1, "test.gos:1: ", want)
	}
}

func TestCopyKeepsLinks(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("links need rights there")
	}
	expectRun(t, `
gos.File.MkdirAll("a/locked")
gos.File.Write("a/locked/file", "x")
os.Symlink("locked/file", "a/link")
os.Chmod("a/locked", 0500)
gos.File.CopyDir("a", "b")
gos.File.CopyDir("a", "b/again")
gos.Archive.TarGz("a.tar.gz", {"in": "a"})
gos.Archive.Zip("a.zip", {".": "a"})
gos.Archive.Untar("a.tar.gz", "t")
gos.Archive.Untar("a.tar.gz", "t")
gos.Archive.Unzip("a.zip", "z")
for _, link := range ["b/link", "b/again/link", "t/in/link", "z/link"] {
	to, _ := os.Readlink(link)
	fmt.Println(to, gos.File.Read(link))
}
info, _ := os.Stat("b/locked")
fmt.Println(info.Mode().Perm())
for _, folder := range ["a", "b", "b/again"] { os.Chmod(folder + "/locked", 0700) }`, strings.Repeat("locked/file x\n", 4)+"-r-x------\n", 0)
}

func TestArchives(t *testing.T) {
	t.Parallel()
	expectRun(t, `
gos.File.MkdirAll("src/deep")
gos.File.Write("src/deep/data", strings.Repeat("data", 1000))
gos.File.Write("tool", "#!")
os.Chmod("tool", 0755)
old := time.Unix(1000000000, 0)
os.Chtimes("tool", old, old)
files := {"bin/tool": "tool"}
files["share"] = "src"
gos.Archive.TarGz("a.tgz", files)
gos.Archive.Zip("a.zip", files)
gos.Archive.Untar("a.tgz", "t/new")
gos.Archive.Unzip("a.zip", "z")
for _, folder := range ["t/new", "z"] {
	info, _ := os.Stat(folder + "/bin/tool")
	fmt.Println(gos.File.Read(folder + "/bin/tool"), len(gos.File.Read(folder + "/share/deep/data")), info.Mode().Perm()&0100 != 0 || runtime.GOOS == "windows", info.ModTime().Equal(old))
}
gos.Archive.Zip("b.zip", {"a": 1})`, "#! 4000 true true\n#! 4000 true true\nFILE:LAST: the archive's \"a\" needs the path of a file, not 1\n", 1)
}

func TestArchivesStayInTheirFolder(t *testing.T) {
	t.Parallel()
	type item struct {
		name, link string
		kind       byte
	}
	folder := t.TempDir()
	attacks := map[string][]item{
		"parent":     {{name: "../out", kind: tar.TypeReg}},
		"inside":     {{name: "a/../../out", kind: tar.TypeReg}},
		"absolute":   {{name: filepath.ToSlash(filepath.Join(folder, "out")), kind: tar.TypeReg}},
		"link":       {{name: "l", link: "..", kind: tar.TypeSymlink}, {name: "l/out", kind: tar.TypeReg}},
		"link away":  {{name: "l", link: "../out", kind: tar.TypeSymlink}},
		"link abs":   {{name: "l", link: "/etc/passwd", kind: tar.TypeSymlink}},
		"link chain": {{name: "a/up", link: "..", kind: tar.TypeSymlink}, {name: "l", link: "a/up/../out", kind: tar.TypeSymlink}},
		"link under": {{name: "a/up", link: "..", kind: tar.TypeSymlink}, {name: "a/up/l", link: "../out", kind: tar.TypeSymlink}},
		"hard link":  {{name: "l", link: "../secret", kind: tar.TypeLink}},
		"device":     {{name: "d", kind: tar.TypeFifo}},
	}
	os.WriteFile(filepath.Join(folder, "secret"), []byte("secret"), 0600)
	calls := []string{}
	for name, items := range attacks {
		var tarred, zipped bytes.Buffer
		packed, packedZip := tar.NewWriter(&tarred), zip.NewWriter(&zipped)
		inZip := true
		for _, item := range items {
			packed.WriteHeader(&tar.Header{Name: item.name, Linkname: item.link, Typeflag: item.kind, Mode: 0644})
			header := &zip.FileHeader{Name: item.name}
			switch item.kind {
			case tar.TypeSymlink:
				header.SetMode(os.ModeSymlink | 0777)
			case tar.TypeReg:
				header.SetMode(0644)
			default:
				inZip = false
			}
			writer, _ := packedZip.CreateHeader(header)
			io.WriteString(writer, item.link)
		}
		packed.Close()
		packedZip.Close()
		os.WriteFile(filepath.Join(folder, name+".tar"), tarred.Bytes(), 0600)
		calls = append(calls, name+".tar")
		if inZip {
			os.WriteFile(filepath.Join(folder, name+".zip"), zipped.Bytes(), 0600)
			calls = append(calls, name+".zip")
		}
	}

	// one program that unpacks what it is told
	script := filepath.Join(folder, "test.gos")
	binary, err := buildScript(t.TempDir(), script, []byte(`in := gos.GetArgs(1)
if strings.HasSuffix(in, ".zip") { gos.Archive.Unzip(in, "target") } else { gos.Archive.Untar(in, "target") }`))
	if err != nil {
		t.Fatal(err)
	}
	for _, call := range calls {
		os.RemoveAll(filepath.Join(folder, "target"))
		cmd := exec.Command(binary, call)
		cmd.Dir = folder
		out, err := cmd.CombinedOutput()
		if err == nil {
			t.Errorf("%s was unpacked", call)
		}
		if !strings.Contains(string(out), call) {
			t.Errorf("%s: %s", call, out)
		}
		if _, err := os.Lstat(filepath.Join(folder, "out")); err == nil {
			t.Fatalf("%s wrote outside the folder", call)
		}
	}
}

func TestDownload(t *testing.T) {
	t.Parallel()
	data := bytes.Repeat([]byte("0123456789"), 300_000)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/file":
			w.Write(data)
		case "/cut":
			w.Header().Set("Content-Length", "100")
			w.Write(data[:10])
		default:
			http.Error(w, "gone", 404)
		}
	}))
	defer server.Close()

	folder := t.TempDir()
	out, code := runScript(t, folder, `url := gos.GetArgs(1)
got := gos.HTTP.Download(url + "/file", "file")
fmt.Println(got.Size, got.SHA256, got.SHA512, len(gos.File.Read("file")))
cut := gos.HTTP.DownloadCatchErr(url + "/cut", "file")
fmt.Println(cut.Err, len(gos.File.Read("file")), cut.SHA256 == "")
missing := gos.HTTP.DownloadCatchErr(url + "/missing", "missing")
fmt.Println(missing.StatusCode, gos.File.Exists("missing"), len(gos.File.Find(".*")))
gos.HTTP.Download(url + "/missing", "missing")`, server.URL)
	want := fmt.Sprintf("3000000 %x %x 3000000\nunexpected EOF 3000000 true\n404 false 0\n", sha256.Sum256(data), sha512.Sum512(data))
	if !strings.HasPrefix(out, want) || !strings.Contains(out, "test.gos:8: GET ") || code != 1 {
		t.Errorf("exit code %d\n%s", code, out)
	}
}

func TestLimits(t *testing.T) {
	t.Parallel()
	expectRun(t, toolScript+`
var now, most atomic.Int64
gos.ForEachN(2, make([]int, 20), (n int)=>{
	running := now.Add(1)
	for { old := most.Load(); if running <= old || most.CompareAndSwap(old, running) { break } }
	time.Sleep(5 * time.Millisecond)
	now.Add(-1)
})
fmt.Println(most.Load())
gos.ForEachN(0, [1], (n int)=>{ fmt.Println("one") })

fmt.Println(gos.Flow.Timeout(time.Minute, (ctx context.Context)=>{ fmt.Println(gos.Exec.Context(ctx).Run(self + "env") != "") }))
start := time.Now()
err := gos.Flow.Timeout(500 * time.Millisecond, (ctx context.Context)=>{
	defer fmt.Println("block ended")
	gos.Exec.Context(ctx).Run(self + "sleep")
	fmt.Println("not reached")
})
fmt.Println(err == gos.ErrTimeout, time.Since(start) < 4 * time.Second)
err = gos.Flow.Timeout(300 * time.Millisecond, (ctx context.Context)=>{
	gos.ForEach([1, 2], (n int)=>{ gos.Exec.Context(ctx).Pipe(self + "sleep").Pipe(self + "cat").Run() })
})
fmt.Println(err)
fmt.Println(gos.Flow.Timeout(50 * time.Millisecond, (ctx context.Context)=>{ time.Sleep(200 * time.Millisecond) }))
gos.Flow.Timeout(time.Minute, (ctx context.Context)=>{ gos.File.Read("nowhere") })`+"\n", strings.Join([]string{
		"2", "one", "true", "<nil>", "block ended", "true true", "timed out", "timed out", "FILE:LAST: open nowhere: no such file or directory\n"}, "\n"), 1)
}

func TestLock(t *testing.T) {
	t.Parallel()
	expectRun(t, `
if gos.GetArgs(1) == "hold" {
	gos.Lock("lock").Wait() // not kept: it must stay locked all the same
	runtime.GC()
	runtime.GC()
	fmt.Println("held")
	time.Sleep(time.Minute)
}
holder := gos.Exec.Start(os.Getenv("TEST_BINARY"), "hold")
<-holder.Lines()
lock := gos.Lock("lock")
fmt.Println(lock.Try(), errors.Is(lock.WaitCatchErr(100 * time.Millisecond), gos.ErrTimeout))
gos.Flow.RunParallel(()=>{ time.Sleep(200 * time.Millisecond); holder.Kill() })
lock.Wait(20 * time.Second)
fmt.Println(gos.Lock("lock").Try(), lock.WaitCatchErr() != nil)
lock.Unlock()
fmt.Println(lock.Try())
gos.Lock("lock").Wait(100 * time.Millisecond)`, "false true\nfalse true\ntrue\nFILE:LAST: lock lock: timed out after 100ms\n", 1)
}

func TestLockWorksWithFlock(t *testing.T) {
	t.Parallel()
	for _, tool := range []string{"flock", "python3"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip("no " + tool)
		}
	}
	expectRun(t, `
lock := gos.Lock("lock")
lock.Wait()
fmt.Println(gos.Exec.RunCatchErr("flock -n lock true").ExitCode)
python := "import fcntl, sys\nf = open('lock')\nfcntl.flock(f, fcntl.LOCK_EX | fcntl.LOCK_NB)\nprint('held', flush=True)\nsys.stdin.read()"
fmt.Println(gos.Exec.RunCatchErr("python3 -c", python).ExitCode)
lock.Unlock()
fmt.Println(gos.Exec.RunCatchErr("flock -n lock true").ExitCode)
holder := gos.Exec.Start("python3 -c", python)
fmt.Println(<-holder.Lines(), lock.Try())
holder.CloseInput()
holder.Wait()
fmt.Println(lock.Try())`, "1\n1\n0\nheld false\ntrue\n", 0)
}

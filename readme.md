# go scripting
- beautified Go syntax
- embedded `gos.*` common sense mini framework to facilitate operations
- supports full Go code


# how to run
- `cat ./samples/01/hello-world.gos | gos`
- `gos ./samples/01/hello-world.gos`
- `chmod +x ./samples/01/hello-world.gos && ./samples/01/hello-world.gos`

- the script runs in your current folder, and its exit code is passed on
- the first run builds the script, next runs start the cached binary from `gos` in your user cache folder (`~/.cache/gos` on Linux)
- it is rebuilt when the script or `gos` changes, and removed after 30 days without a run

- `gos build script.gos` makes a program that runs without `gos` and Go; `GOOS=windows gos build script.gos` makes it for another system; `gos build -ldflags=-H=windowsgui script.gos` adds linker flags to gos's own (`-s -w`), and so does `-ldflags` in `GOFLAGS`
- `gos check script.gos` shows the errors without running it
- `gos test script.gos` runs the `func TestX(t *testing.T)` tests in `script_test.gos` next to it, for scripts with a `func main`. Flags are those of `go test`: `-run`, `-v`


# two styles
- straight to the point: the script runs from top to bottom

```go
#!/usr/bin/env gos

gos.Exec.Run("go build -o app .")
gos.ForEach(["web1", "web2", "web3"], (host string)=>{
	gos.Exec.Run("scp app", host + ":/srv/")
})
```

- Go style: with a `func main()`, it is a Go program. Any Go program in a single file runs as it is

```go
#!/usr/bin/env gos

func main() {
	fmt.Println("hello world")
}
```

- in the first style, functions see the script's variables; `return` and `defer` only work inside functions


# how to install
- needs: [Go](https://go.dev/dl) 1.24 or newer on the `PATH`, nothing else
- download: take the package for your system from [releases](https://github.com/codemodify/gos/releases) and put `gos` in a folder on your `PATH`. There are packages for Linux, macOS, Windows, FreeBSD, OpenBSD and NetBSD, on amd64 and arm64
- go: `go install github.com/codemodify/gos@latest`
- `gos version` shows what you have. Versions are dates: `2026.12.13`


# how to get highlighting, errors and completion in VS Code
- download `gos-vscode_<version>.vsix` from [releases](https://github.com/codemodify/gos/releases), then `code --install-extension gos-vscode_<version>.vsix`


# where to start
- check the samples folder
- start at `samples/01/hello-world.gos`
- move to next sample, they build incrementally on each other
- check `samples/05/parallel-cp.gos` it shows a parallelized version of the CP


# beautified Go syntax
- it is a mix of best parts from Go / JS / Rust
- `{"a": 1}` is a `map[string]any`
- `["a", "b"]` is a `[]string`; the same goes for `int`, `float64`, `bool` and lists of them. Anything else, variables too, makes it a `[]any`: write `[]string{a, b}` then
- `(a int)=>{...}` is a `func(a int) {...}`, `(a int) string =>{...}` returns a `string`
- they work anywhere a value does, also inside each other
- standard library imports are added for you
- any Go package works: `import "gopkg.in/yaml.v3@v3.0.1"` downloads it on the first run. Keep the version, or the script may get a newer one on another machine
- a module on this machine works too: `import "example.com/tools/vm@../tools"` builds with the module in the folder `../tools` (beside the script's folder, or a full path, or one that starts with `~/`), as it is there. Scripts that share code keep it in such a module; a change in it builds them again
- when that module needs others of its workspace, name the `go.work`: the line `//gos:work ~/src/go.work` makes imports find every module in it, also without an `@`. The script is built again only when a module it uses changes
- `//go:embed templates/*` puts files into the program; the paths start at the script's folder
- arguments: `gos.GetArgs(1)`, or Go's `flag` package for flags and `-h`. For commands with their own flags, use a module such as `import "goframework.io/cliflags"`
- below is everything-in-one showcase

```go
#!/usr/bin/env gos

func main() {
	var a = "hello world"
	var b = 1
	var c = 2.0
	var d = true
	var e = {
		"a": a,
		"b": b,
		"c": c,
		"d": d,
	}
	var f = [
		a,
		b,
		c,
		d,
	]
	var g =	gos.Helpers.Strings.Format("%s", "hello world")
	var h = [
		a,
		b,
		c,
		d,
	]

	// first runs BLOCK-A then BLOCK-B
	gos.Flow.Run(()=>{
		//
		// BLOCK-A
		//
		gos.Terminal.Println(a)
		gos.Terminal.Println(b)
		gos.Terminal.Println(c)
		gos.Terminal.Println(d)
	}).Run(()=>{
		//
		// BLOCK-B
		//
		gos.Terminal.Println(e)
		gos.Terminal.Println(f)
		gos.Terminal.Println(g)
		gos.Terminal.Println(h)
	})

	// runs BLOCK-A at the same time with BLOCK-B
	gos.Flow.RunParallel(()=>{
		//
		// BLOCK-A
		//
		gos.Terminal.Println(a)
		gos.Terminal.Println(b)
		gos.Terminal.Println(c)
		gos.Terminal.Println(d)
	}).RunParallel(()=>{
		//
		// BLOCK-B
		//
		gos.Terminal.Println(e)
		gos.Terminal.Println(f)
		gos.Terminal.Println(g)
		gos.Terminal.Println(h)
	}).OnDone(()=>{
		gos.Terminal.Println("PARALLEL CODE DONE")
	})

	gos.Terminal.Println("POST PARALLEL continue")
}
```


# good to know
- a script is one file: other Go code of yours has to be a module that it imports, and a `go.mod` next to the script is not read
- the first run of a script is a `go build`: it takes a second or more, and memory. `GOFLAGS`, `GOMEMLIMIT` and `GOPROXY` work as for `go build`, so `GOFLAGS=-p=4 GOMEMLIMIT=2GiB gos script.gos` keeps it small, and `GOPROXY=off` keeps it from downloading anything. To limit memory for certain, start `gos` under your system's own limit: the script runs under it too
- what a script leaves behind is cleaned up when it ends, fails, or is stopped with Ctrl-C or SIGTERM. Go's own `os.Exit` skips that: use `gos.Exit`. So does a crash in a script without a `func main`
- on Windows there is no `#!` line: start scripts with `gos script.gos`
- names in `gos.*` may still change between releases


# how to compare it with bash, Python, PowerShell and bat
- open `docs/comparison.html` in a browser


# how to make a release
- `gos release.gos` tests, then builds every package and their checksums into `dist/<today's date>`, or `gos release.gos 2026.12.13` for another date
- it publishes nothing: tag the commit with the same date, and upload the files


# dox - embedded common sense mini framework
commands run without a shell, and a failure stops the script and shows its line

| | |
|---|---|
| `gos.Exec.Run("cp -r", from, to)` | returns the output without the newlines at its end, as `$(...)` in a shell; values after the command are passed as they are, spaces included |
| `gos.Exec.RunIgnoreErr(...)` | the same, but goes on after a failure |
| `gos.Exec.RunCatchErr(...)` | returns `.Output`, `.Stdout`, `.Stderr` (also without the newlines at their end), `.ExitCode` and `.Err` |
| `gos.Exec.Interactive("vim", file)` | connects the command to the terminal |
| `gos.Exec.Pipe("ps aux").Pipe("sort").Run()` | pipes; also `.RunIgnoreErr()`, `.RunCatchErr()`, `.ToFile(path)`, `.AppendToFile(path)` |
| `gos.Exec.In("src").Env("A=1").Run("make")` | how to run it, for all of these calls: `.In(folder)`, `.Env(...)`, `.Clean()` for only `HOME` and `PATH`, `.Timeout(time.Minute)`, `.Stdin(text)`, `.Tee("log.txt")` to also write the output to a file, `.Group()`, `.Files(...)` for open files 3, 4 and so on |
| `p := gos.Exec.Start("server")` | runs next to the script: `p.Wait()`, `p.Wait(time.Second)`, `p.Lines()`, `p.Write(line)`, `p.CloseInput()`, `p.Signal(syscall.SIGTERM)`, `p.Kill()`, `p.Running()`, `p.Pid`. `p.Wait` returns what `RunCatchErr` does |
| `gos.Exec.Group().Start(...)` | ties the command and all it starts to the script: killed together by a timeout, by `p.Kill()`, when the command ends and when the script ends |
| `gos.ForEach(items, (item string)=>{...})` | runs the block for every item, several at the same time, and waits; `gos.ForEachN(4, items, ...)` runs at most 4 at once |
| `gos.CountBy(lines, (line string) string =>{...}).Top(5)` | counts the items for which the block returns the same, the biggest first; each has `.Name` and `.Count` |
| `gos.Flow.Run(...)`, `.RunParallel(...)`, `.OnDone(...)` | blocks in order or in parallel; the script waits for them before it exits |
| `err := gos.Flow.Timeout(time.Minute, (ctx context.Context)=>{...})` | a time limit for a block; `gos.ErrTimeout` when it is over. Commands started with `gos.Exec.Context(ctx)` are killed then, other code in the block can check `ctx` |
| `gos.File.Read`, `Lines`, `Write`, `Append`, `Exists` | text files |
| `gos.File.Find("src/**/*.go")`, `gos.File.Walk(folder, ...)` | finds files; `**` is any number of folders, except hidden ones |
| `gos.File.Copy`, `CopyDir`, `Move`, `Remove`, `RemoveAll`, `MkdirAll` | files and folders |
| `gos.File.Temp()` | a new folder that is removed when the script ends |
| `gos.Archive.TarGz("app.tar.gz", {"bin/app": path})`, `Untar(file, folder)`, `Zip`, `Unzip` | archives; unpacking never writes outside the folder |
| `gos.JSON.Parse(text).Get("users", 0, "name")` | JSON of any shape; then `.String()`, `.Int()`, `.Float()`, `.Bool()`, `.List()`, `.Map()`, `.Has(...)` |
| `config.Get("server").Set("port", 8080)` | changes or adds a value in parsed JSON; `gos.JSON.Format(config)` keeps the order of the names |
| `gos.JSON.ParseInto(text, &value)`, `gos.JSON.Format(value)` | JSON to and from your own types |
| `gos.HTTP.Get(url)`, `gos.HTTP.Post(url, contentType, body)` | web requests; `GetCatchErr` and `PostCatchErr` return `.Body`, `.StatusCode` and `.Err` |
| `gos.HTTP.Download(url, path)` | a file of any size; returns `.SHA256`, `.SHA512` and `.Size`. `DownloadCatchErr` also has `.StatusCode` and `.Err` |
| `gos.Lock("build.lock").Wait(time.Minute)` | one program at a time: `.Wait()`, `.Try()`, `.WaitCatchErr(...)`, `.Unlock()`. Works together with `flock` and Python's `fcntl.flock` |
| `gos.OnInterrupt(()=>{...})`, `gos.Exit(3)` | a last block before the script is stopped; an exit code of your own |
| `gos.GetArgs(1)` | the script's arguments |
| `gos.Terminal.Println(...)`, `gos.Terminal.Printf(...)` | output; `gos.Terminal.Eprintln(...)` goes to stderr |
| `gos.Helpers.Strings.Format(...)` | like `fmt.Sprintf` |

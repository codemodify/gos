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

- `gos build script.gos` makes a program that runs without `gos` and Go; `GOOS=windows gos build script.gos` makes it for another system
- `gos check script.gos` shows the errors without running it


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
- move to next sample, they build incrementatlly on each other
- check `samples/05/pcp.gos` it shows a parallelized version of the CP


# beautified Go syntax
- it is a mix of best parts from Go / JS / Rust
- `{"a": 1}` is a `map[string]any`
- `["a", "b"]` is a `[]string`; the same goes for `int`, `float64`, `bool` and lists of them. Anything else, variables too, makes it a `[]any`: write `[]string{a, b}` then
- `(a int)=>{...}` is a `func(a int) {...}`, `(a int) string =>{...}` returns a `string`
- they work anywhere a value does, also inside each other
- standard library imports are added for you
- any Go package works: `import "gopkg.in/yaml.v3@v3.0.1"` downloads it on the first run. Keep the version, or the script may get a newer one on another machine
- a module on this machine works too: `import "example.com/tools/vm@../tools"` builds with the module in the folder `../tools` (beside the script's folder, or a full path), as it is there. Scripts that share code keep it in such a module; a change in it builds them again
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
- a script is one file: it can't use other files of yours, and a `go.mod` next to it is not read
- `//go:embed` doesn't find files next to the script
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
| `gos.Exec.Run("cp -r", from, to)` | returns the output; values after the command are passed as they are, spaces included |
| `gos.Exec.RunIgnoreErr(...)` | the same, but goes on after a failure |
| `gos.Exec.RunCatchErr(...)` | returns `.Output`, `.ExitCode` and `.Err` |
| `gos.Exec.Interactive("vim", file)` | connects the command to the terminal |
| `gos.Exec.Pipe("ps aux").Pipe("sort").Run()` | pipes; also `.RunIgnoreErr()`, `.RunCatchErr()`, `.ToFile(path)`, `.AppendToFile(path)` |
| `gos.ForEach(items, (item string)=>{...})` | runs the block for every item, several at the same time, and waits |
| `gos.CountBy(lines, (line string) string =>{...}).Top(5)` | counts the items for which the block returns the same, the biggest first; each has `.Name` and `.Count` |
| `gos.Flow.Run(...)`, `.RunParallel(...)`, `.OnDone(...)` | blocks in order or in parallel; the script waits for them before it exits |
| `gos.File.Read`, `Lines`, `Write`, `Append`, `Exists`, `Find` | text files |
| `gos.JSON.Parse(text).Get("users", 0, "name")` | JSON of any shape; then `.String()`, `.Int()`, `.Float()`, `.Bool()`, `.List()`, `.Map()`, `.Has(...)` |
| `config.Get("server").Set("port", 8080)` | changes or adds a value in parsed JSON; `gos.JSON.Format(config)` keeps the order of the names |
| `gos.JSON.ParseInto(text, &value)`, `gos.JSON.Format(value)` | JSON to and from your own types |
| `gos.HTTP.Get(url)`, `gos.HTTP.Post(url, contentType, body)` | web requests; `GetCatchErr` and `PostCatchErr` return `.Body`, `.StatusCode` and `.Err` |
| `gos.GetArgs(1)` | the script's arguments |
| `gos.Terminal.Println(...)`, `gos.Terminal.Printf(...)` | output |
| `gos.Helpers.Strings.Format(...)` | like `fmt.Sprintf` |

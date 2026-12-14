# gos

For [gos](https://github.com/codemodify/gos) scripts: `.gos` files, and files starting with `#!/usr/bin/env gos`.

- highlighting, built on the Go grammar that comes with VS Code
- errors, when a script is opened or saved. It needs `gos` on the `PATH`, or its path in the `gos.path` setting, and Go on the `PATH` too. After changing the `PATH`, log out and in again so that VS Code sees it. Scripts are compiled for this, never run
- completion for `gos.*`

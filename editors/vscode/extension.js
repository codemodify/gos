const vscode = require('vscode');
const { execFile } = require('child_process');
const completions = require('./completions.json');
const { parseErrors } = require('./errors.js');

function activate(context) {
  const diagnostics = vscode.languages.createDiagnosticCollection('gos');
  const running = new Map(); // the latest check of each file
  let missingShown = false;

  // gos check compiles the script, and never runs it
  function check(document) {
    if (document.languageId !== 'gos' || document.uri.scheme !== 'file' || !vscode.workspace.isTrusted) {
      return;
    }
    const key = document.uri.toString();
    const version = document.version;
    running.get(key)?.kill();

    const program = vscode.workspace.getConfiguration('gos').get('path');
    const child = execFile(program, ['check', document.fileName], (error, stdout, stderr) => {
      if (running.get(key) !== child) {
        return; // a newer check took over, or the file was closed
      }
      running.delete(key);

      if (error?.code === 'ENOENT') {
        if (!missingShown) {
          missingShown = true;
          vscode.window.showWarningMessage(`"${program}" was not found, so errors in gos scripts are not shown. Install gos, or set gos.path.`);
        }
        return;
      }
      if (document.version !== version) {
        return; // edited meanwhile: the lines may have moved
      }
      diagnostics.set(document.uri, (error ? parseErrors(stderr, document.fileName) : []).map(({ line, message }) => {
        const text = document.lineAt(Math.min(line, document.lineCount) - 1);
        const start = text.firstNonWhitespaceCharacterIndex;
        const range = new vscode.Range(text.lineNumber, start, text.lineNumber, text.text.length);
        const diagnostic = new vscode.Diagnostic(range, message, vscode.DiagnosticSeverity.Error);
        diagnostic.source = 'gos';
        return diagnostic;
      }));
    });
    running.set(key, child);
  }

  function forget(document) {
    const key = document.uri.toString();
    running.get(key)?.kill();
    running.delete(key);
    diagnostics.delete(document.uri);
  }

  const completionProvider = {
    provideCompletionItems(document, position) {
      const before = document.lineAt(position).text.slice(0, position.character);
      const match = /(?:^|[^\w.])(gos(?:\.\w+)*)\.\w*$/.exec(before);
      const names = match && completions[match[1]];
      return Object.entries(names || {}).map(([name, description]) => {
        const [first, ...rest] = description.split('\n');
        const isCall = first.startsWith('(');
        const item = new vscode.CompletionItem(name, isCall ? vscode.CompletionItemKind.Method : vscode.CompletionItemKind.Module);
        item.detail = isCall ? name + first : first;
        item.documentation = rest.join('\n');
        return item;
      });
    },
  };

  context.subscriptions.push(
    diagnostics,
    vscode.languages.registerCompletionItemProvider('gos', completionProvider, '.'),
    vscode.workspace.onDidOpenTextDocument(check),
    vscode.workspace.onDidSaveTextDocument(check),
    vscode.workspace.onDidCloseTextDocument(forget),
    vscode.workspace.onDidGrantWorkspaceTrust(() => vscode.workspace.textDocuments.forEach(check)),
  );
  vscode.workspace.textDocuments.forEach(check);
}

module.exports = { activate };

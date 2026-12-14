// parseErrors reads what gos check prints: one "file:line: message" per error,
// with more lines of the same message indented. An error without a line, such
// as a missing Go, is shown on the first line.
function parseErrors(output, file) {
  const errors = [];
  for (const line of output.split(/\r?\n/)) {
    const text = line.replace(/^err: /, '');
    const at = text.startsWith(file + ':') && /^(\d+):(?:\d+:)? ?(.*)$/.exec(text.slice(file.length + 1));
    if (at) {
      errors.push({ line: Math.max(1, Number(at[1])), message: at[2] });
    } else if (/^\s/.test(line) && errors.length > 0) {
      errors[errors.length - 1].message += '\n' + line.trim();
    }
  }
  if (errors.length === 0 && output.trim() !== '') {
    errors.push({ line: 1, message: output.trim().replace(/^err: /, '') });
  }
  return errors;
}

module.exports = { parseErrors };

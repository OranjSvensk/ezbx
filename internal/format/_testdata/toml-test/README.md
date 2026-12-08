# toml-test cases for TOML 1.1

These files are the TOML 1.1.0 cases of the official, language-independent
[toml-test](https://github.com/toml-lang/toml-test) suite, version `v1.6.0`,
copied unchanged as listed in its `tests/files-toml-1.1.0` (kept here as
`files-toml-1.1.0`). They are MIT licensed; see `COPYING`.

- `valid/*.toml` must parse, and give the value in the `.json` file beside it,
  written as toml-test's tagged JSON (`{"type": "integer", "value": "99"}`).
- `invalid/*.toml` must be refused.

Some listed files are not stored here, because the repository's privacy scan
refuses them: `valid/spec/string-5.toml` and `.json` (the TOML spec's example
Windows paths), `valid/string/hex-escape.json` (`\\x0d` reads like a network
path), and eight files holding NUL bytes or UTF-16 text. The Go test
(`builtCases` in `toml_test.go`) builds those cases itself, with the same
bytes.

To update, copy the files listed in a newer release's `tests/files-toml-1.1.0`
the same way and change the version above.

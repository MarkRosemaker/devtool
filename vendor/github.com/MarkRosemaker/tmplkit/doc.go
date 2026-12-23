// Package tmplkit formats Go templates, as gofmt formats Go code: Format runs
// gotmplfmt and makes sure the template still renders what it did. Vet
// reports what in Hugo templates Hugo finds only when it renders them, and
// what breaks the contract a partial declares. Lint reports a partial or
// render hook without a contract, and Doc documents each by its contract,
// as go doc does Go code.
package tmplkit

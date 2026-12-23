// Package hugorepo runs Hugo and its module tooling in a checkout, such as a
// GitHub repository opened with ghrepo, as gorepo runs Go's: whether a
// repository is a Hugo module or theme, the modules it imports, its module
// dependencies, a lint of its templates, a vet of them with those of the
// modules it imports, and a strict build of its example site with the share
// of its templates that build uses.
package hugorepo

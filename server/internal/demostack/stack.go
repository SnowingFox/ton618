// Package demostack carries a minimal three-layer example used to demo stacked
// diffs: a type, a method on it, and tests for that method.
package demostack

// Layer is one named layer of the demo stack. It exists only to show how a
// dependent chain of pull requests is reviewed and merged.
type Layer struct {
	Name string
}

// New returns a Layer carrying the given name.
func New(name string) Layer {
	return Layer{Name: name}
}

// Describe renders the layer's name with a stable prefix, so callers can log a
// layer without knowing how it is stored.
func (l Layer) Describe() string {
	return "layer: " + l.Name
}

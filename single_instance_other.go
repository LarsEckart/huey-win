//go:build !windows

package main

// Single-instance activation is Windows-specific; keep other development
// platforms building without changing their launch behavior.
type singleInstance struct{}

func acquireSingleInstance() (*singleInstance, bool, error) {
	return &singleInstance{}, true, nil
}

func (*singleInstance) Activate() error { return nil }
func (*singleInstance) Listen(func())   {}
func (*singleInstance) Close()          {}
func restoreWindow()                    {}

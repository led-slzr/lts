//go:build !unix

package opener

func lockTyping() (func(), error) { return func() {}, nil }

package registry

import (
	"github.com/bakhod1r/go-anything/internal/lang"
	"github.com/bakhod1r/go-anything/internal/lang/cfam"
	"github.com/bakhod1r/go-anything/internal/lang/csharp"
	"github.com/bakhod1r/go-anything/internal/lang/java"
	"github.com/bakhod1r/go-anything/internal/lang/kotlin"
	"github.com/bakhod1r/go-anything/internal/lang/node"
	"github.com/bakhod1r/go-anything/internal/lang/php"
	"github.com/bakhod1r/go-anything/internal/lang/python"
	"github.com/bakhod1r/go-anything/internal/lang/ruby"
)

// Default returns the registry with every language built so far.
func Default() *lang.Registry {
	return lang.NewRegistry(node.New(), python.New(), php.New(), ruby.New(), java.New(), kotlin.New(), csharp.New(), cfam.NewC(), cfam.NewCPP(), cfam.NewRust())
}

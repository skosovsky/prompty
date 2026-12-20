package main

import (
	p "github.com/skosovsky/prompty"
	"testing"
)

func TestPhysicalExchange(t *testing.T) {
	for _, provider := range []string{"openai", "anthropic", "gemini", "ollama", "external"} {
		for _, mode := range []p.StreamMode{"", p.StreamBuffered, p.StreamNative} {
			for _, scenario := range []string{"unsupported", "success", "length", "refusal", "cancel-before", "rate", "controlled", "cut", "cancel-first", "unknown"} {
				if mode == "" && scenario == "cancel-first" || mode != p.StreamNative && scenario == "unknown" {
					continue
				}
				if provider == "ollama" && scenario == "refusal" {
					continue
				}
				label := string(mode)
				if label == "" {
					label = "sync"
				}
				t.Run(provider+"/"+label+"/"+scenario, func(t *testing.T) {
					// Arrange.
					fx := newExchange(t, provider, mode, scenario)
					// Act.
					fx.invoke(t)
					// Assert.
					fx.verify(t)
				})
			}
		}
	}
}

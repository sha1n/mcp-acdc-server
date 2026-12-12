package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestExecute_CompletionGeneratesAScriptForEachShell(t *testing.T) {
	tests := []struct {
		shell  string
		marker string
	}{
		{shell: "zsh", marker: "#compdef acdc-mcp"},
		{shell: "bash", marker: "# bash completion V2 for acdc-mcp"},
		{shell: "fish", marker: "# fish completion for acdc-mcp"},
		{shell: "powershell", marker: "# powershell completion for acdc-mcp"},
	}

	for _, tt := range tests {
		t.Run(tt.shell, func(t *testing.T) {
			var err error

			out := captureStdout(t, func() {
				err = Execute("test", "test", "acdc-mcp", []string{"completion", tt.shell})
			})

			require.NoError(t, err)
			assert.Contains(t, out, tt.marker)
		})
	}
}

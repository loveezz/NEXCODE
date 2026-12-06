package pystatic

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	maxInput    = 64 << 10
	maxResponse = 160 << 10
)

//go:embed runtime.py
var runtimeScript string

//go:embed main.py
var mainScript string

// Run invokes a bundled analyzer whose extract function receives source as data.
func Run(ctx context.Context, python, script, code string, result any) (string, error) {
	if len(code) > maxInput || !utf8.ValidString(code) {
		return "invalid_input", nil
	}
	cmd := exec.CommandContext(ctx, python, "-I", "-S", "-B", "-W", "ignore::SyntaxWarning",
		"-c", runtimeScript+"\n"+script+"\n"+mainScript)
	cmd.Env = []string{}
	if systemRoot := os.Getenv("SystemRoot"); systemRoot != "" {
		cmd.Env = append(cmd.Env, "SystemRoot="+systemRoot)
	}
	cmd.Stdin = strings.NewReader(code)
	var output limitedBuffer
	cmd.Stdout = &output
	cmd.WaitDelay = 50 * time.Millisecond
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", fmt.Errorf("Python static analysis failed: %w", err)
	}
	var status struct {
		Reason string `json:"reason"`
	}
	data := output.Bytes()
	if err := json.Unmarshal(data, &status); err != nil {
		return "", err
	}
	if status.Reason == "memory_limit" {
		return "", errors.New("Python static analysis reached its memory limit")
	}
	if status.Reason != "" {
		return status.Reason, nil
	}
	return "", json.Unmarshal(data, result)
}

type limitedBuffer struct{ bytes.Buffer }

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if len(p) > maxResponse-b.Len() {
		return 0, errors.New("Python static analysis output limit")
	}
	return b.Buffer.Write(p)
}

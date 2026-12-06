package codesim

import (
	"context"
	_ "embed"
	"errors"
	"nexcode/internal/pystatic"
)

//go:embed tokenize_python.py
var tokenScript string

// TokenStream returns normalized tokens for exact comparison of Python code.
func TokenStream(ctx context.Context, python, code string) ([]string, string, error) {
	var result struct {
		Tokens []string `json:"tokens"`
	}
	reason, err := pystatic.Run(ctx, python, tokenScript, code, &result)
	if err == nil && reason == "" && result.Tokens == nil {
		err = errors.New("invalid Python token response")
	}
	return result.Tokens, reason, err
}

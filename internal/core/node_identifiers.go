// Detects identifier tokens before opening the lexical node search path.

package core

import (
	"regexp"
	"strings"
)

// Match the ASCII word boundaries and identifier grammar in migration 0028.
var identifierPattern = regexp.MustCompile(`\b[A-Za-z][A-Za-z0-9]*-[0-9]+\b`)

func identifierTokens(query string) []string {
	var tokens []string
	seen := make(map[string]bool)
	for _, match := range identifierPattern.FindAllString(query, -1) {
		token := strings.ToLower(match)
		if !seen[token] {
			seen[token] = true
			tokens = append(tokens, token)
		}
	}
	return tokens
}

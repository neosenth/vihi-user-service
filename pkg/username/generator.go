package username

import (
	"crypto/rand"
	"fmt"
	"math/big"
)

var (
	adjectives = []string{
		"swift", "bright", "calm", "bold", "brave", "clever", "cool", "daring",
		"eager", "fierce", "gentle", "happy", "jolly", "kind", "lively", "mighty",
		"noble", "proud", "quick", "radiant", "sharp", "smart", "swift", "tough",
		"wise", "zealous", "active", "bold", "brave", "calm", "clever", "cool",
		"daring", "eager", "fierce", "gentle", "happy", "jolly", "kind", "lively",
		"mighty", "noble", "proud", "quick", "radiant", "sharp", "smart", "swift",
		"tough", "wise", "zealous",
	}

	nouns = []string{
		"tiger", "eagle", "wolf", "lion", "bear", "hawk", "fox", "panther",
		"falcon", "jaguar", "leopard", "shark", "dragon", "phoenix", "raven", "owl",
		"hawk", "falcon", "eagle", "wolf", "tiger", "lion", "bear", "fox",
		"panther", "jaguar", "leopard", "shark", "dragon", "phoenix", "raven", "owl",
		"hawk", "falcon", "eagle", "wolf", "tiger", "lion", "bear", "fox",
		"panther", "jaguar", "leopard", "shark", "dragon", "phoenix", "raven", "owl",
	}
)

// GenerateRandomUsername generates a random username in the format: adjective + noun + number
// Example: SwiftTiger42
func GenerateRandomUsername() (string, error) {
	adjIndex, err := rand.Int(rand.Reader, big.NewInt(int64(len(adjectives))))
	if err != nil {
		return "", fmt.Errorf("failed to generate random adjective index: %w", err)
	}

	nounIndex, err := rand.Int(rand.Reader, big.NewInt(int64(len(nouns))))
	if err != nil {
		return "", fmt.Errorf("failed to generate random noun index: %w", err)
	}

	// Generate a random 2-digit number
	num, err := rand.Int(rand.Reader, big.NewInt(100))
	if err != nil {
		return "", fmt.Errorf("failed to generate random number: %w", err)
	}

	adjective := adjectives[adjIndex.Int64()]
	noun := nouns[nounIndex.Int64()]
	number := num.Int64()

	// Capitalize first letter of adjective and noun
	adjective = capitalize(adjective)
	noun = capitalize(noun)

	return fmt.Sprintf("%s%s%d", adjective, noun, number), nil
}

// capitalize capitalizes the first letter of a string
func capitalize(s string) string {
	if len(s) == 0 {
		return s
	}
	return string(s[0]-32) + s[1:]
}

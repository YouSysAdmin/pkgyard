package crypto

// tokenBytes is the randomness of every secret a caller is handed once: access, service account and webhook ones.
const tokenBytes = 32

// NewSecret is a fresh secret with prefix, which says what kind of secret it is.
func NewSecret(prefix string) string {
	return prefix + RandomToken(tokenBytes)
}

// NewToken is a fresh bearer secret with prefix and the hash that is stored in its place.
func NewToken(prefix string) (secret, hash string) {
	secret = NewSecret(prefix)

	return secret, HashToken(secret)
}

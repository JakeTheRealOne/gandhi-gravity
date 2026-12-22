package vault

// MaskSecret returns a display-only masked form of a secret. It never reveals
// enough characters to reconstruct the secret.
func MaskSecret(secret string) string {
	n := len(secret)
	switch {
	case n >= 16:
		return secret[:6] + "..." + secret[n-4:]
	case n >= 10:
		return secret[:2] + "..." + secret[n-2:]
	case n > 0:
		return "••••"
	default:
		return ""
	}
}

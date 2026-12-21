package storage

// rotatingStore is implemented by stores that can hold one login under more
// than one key. The plaintext file does: login also writes the token under the
// host key for older Go SDKs. A wrapper that doesn't implement putRotated gets
// a plain Put, which doesn't update the other entries.
type rotatingStore interface {
	putRotated(key string, e Entry, oldRefreshToken string) error
}

// PutRotated stores e under key after a refresh that replaced oldRefreshToken.
// It also gives e's token to every other entry that still holds
// oldRefreshToken. A single-use refresh token, such as one from a device code
// login, is retired by the refresh that replaced it, and the server revokes
// the whole login when a retired token is sent again. Without this, a command
// that reads the other key sends the retired token and ends the session.
func PutRotated(s Store, key string, e Entry, oldRefreshToken string) error {
	if r, ok := s.(rotatingStore); ok && oldRefreshToken != "" {
		return r.putRotated(key, e, oldRefreshToken)
	}
	return s.Put(key, e)
}

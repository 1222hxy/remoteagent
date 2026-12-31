package credential

// Linux uses a 0600 file inside the verified 0700 profile directory.
// This is explicitly disclosed before the user opts in.
func protect(b []byte) ([]byte, error)   { return b, nil }
func unprotect(b []byte) ([]byte, error) { return b, nil }

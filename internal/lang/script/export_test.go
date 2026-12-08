package script

// FailureTextForTest exposes failureText to the external test package.
func FailureTextForTest(stdout, stderr string) string { return failureText(stdout, stderr) }

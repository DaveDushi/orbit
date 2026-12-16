package agent

// SetMaxMailToWorkBytes sets work_from_mail's size limit for a test; the returned func restores it.
func SetMaxMailToWorkBytes(n int) func() {
	old := maxMailToWorkBytes
	maxMailToWorkBytes = n
	return func() { maxMailToWorkBytes = old }
}

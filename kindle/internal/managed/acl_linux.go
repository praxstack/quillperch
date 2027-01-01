package managed

// On Linux the group permission bits include the POSIX ACL mask.
func safeACL(string) bool { return true }

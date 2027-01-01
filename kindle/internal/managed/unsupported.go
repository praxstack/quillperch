//go:build !darwin && !linux

package managed

// Unix ownership and modes do not show who can change a file here. No settings
// are read, so there are no rules to enforce and nothing is turned off.
func Load() Policy { return unrestricted("unsupported") }

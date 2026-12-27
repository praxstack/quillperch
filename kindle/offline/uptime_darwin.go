package main

// #include <time.h>
import "C"

// Darwin CLOCK_MONOTONIC counts sleep. CLOCK_UPTIME_RAW does not.
func readerUptime() int64 {
	return int64(C.clock_gettime_nsec_np(C.CLOCK_MONOTONIC) / 1e6)
}

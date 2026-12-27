package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
)

const maxLight = 24

// readerLight reads the Kindle's front light, or sets it first.
func readerLight(ctx context.Context, value string) (int, error) {
	if value != "" {
		if _, err := command(ctx, "lipc-set-prop", "com.lab126.powerd", "flIntensity", value); err != nil {
			return 0, err
		}
	}
	got, err := command(ctx, "lipc-get-prop", "com.lab126.powerd", "flIntensity")
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(got)
}

func (a *app) serveLight(w http.ResponseWriter, r *http.Request, value string) {
	if value != "" {
		if n, err := strconv.Atoi(value); err != nil || n < 0 || n > maxLight || strconv.Itoa(n) != value {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
	}
	if a.light == nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	level, err := a.light(r.Context(), value)
	if err != nil || level < 0 || level > maxLight {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	json.NewEncoder(w).Encode(map[string]int{"light": level})
}

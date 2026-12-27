package main

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func privateDir(path string) error {
	if err := os.MkdirAll(path, 0700); err != nil {
		return err
	}
	if s, err := os.Lstat(path); err != nil || !s.IsDir() || s.Mode().Perm() != 0700 {
		return os.ErrPermission
	}
	return nil
}

func (x *tool) capture(reader bool) ([]byte, error) {
	if !reader {
		data, _, err := x.client.send("GET", "/screenshot", nil, 14*time.Second)
		if err != nil {
			return nil, err
		}
		config, err := png.DecodeConfig(bytes.NewReader(data))
		if err == nil && int64(config.Width)*int64(config.Height) <= maxPixels {
			if _, err = png.Decode(bytes.NewReader(data)); err == nil {
				return data, nil
			}
		}
		return nil, internal("The Mac app did not return a complete PNG.")
	}
	k, err := x.connection()
	if err != nil {
		return nil, err
	}
	data, err := k.run(readScreen)
	if err != nil {
		return nil, err
	}
	header, pixels, ok := bytes.Cut(data, []byte("\n"))
	fields := strings.Fields(string(header))
	bad := refused("The Kindle reported an unsupported screen size, stride or depth.", "")
	if !ok || len(fields) != 3 || fields[0] != "600,800" || fields[2] != "8" {
		return nil, bad
	}
	stride, err := strconv.Atoi(fields[1])
	if err != nil || stride < 600 || stride > 1024 || stride%2 != 0 {
		return nil, bad
	}
	if len(pixels) != stride*800 {
		return nil, &problem{exitUnsaved, "incomplete", "The Kindle picture was cut short.", ""}
	}
	var buf bytes.Buffer
	err = png.Encode(&buf, &image.Gray{Pix: pixels, Stride: stride, Rect: image.Rect(0, 0, 600, 800)})
	return buf.Bytes(), err
}

func screenshot(reader bool) func(*tool, []string, map[string]string) (*answer, error) {
	return func(x *tool, pos []string, opt map[string]string) (*answer, error) {
		name := "Desk"
		if reader {
			name = "Kindle"
		}
		if len(pos) > 1 || len(pos) == 1 && !strings.EqualFold(filepath.Ext(pos[0]), ".png") {
			return nil, usage("Give one picture filename ending in .png.")
		}
		data, err := x.capture(reader)
		if err != nil {
			return nil, err
		}
		fail := &problem{exitUnsaved, "unsaved", "Could not save the picture to a new private PNG file.", ""}
		var path string
		if len(pos) == 0 {
			home, e := os.UserHomeDir()
			dir := filepath.Join(home, "Pictures", "Quillperch")
			if e != nil || privateDir(dir) != nil {
				return nil, fail
			}
			path = filepath.Join(dir, name+x.now().Format(" 2006-01-02 15.04.05.000000")+".png")
		} else if path, err = filepath.Abs(pos[0]); err != nil {
			return nil, fail
		}
		f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
		if err != nil {
			return nil, fail
		}
		_, err = f.Write(data)
		if f.Close() != nil || err != nil {
			os.Remove(path)
			return nil, fail
		}
		if _, ok := opt["open"]; ok {
			if openMac(path) != nil {
				return nil, internal("The picture was saved but macOS could not open " + path + ".")
			}
		}
		return &answer{map[string]any{"path": path}, path}, nil
	}
}

func openMac(args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "/usr/bin/open", args...).Run()
}

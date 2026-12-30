package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/md5"
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
)

type tarEntry struct {
	hdr  *tar.Header
	body []byte
}

func readTgz(raw []byte) ([]tarEntry, error) {
	gz, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	var entries []tarEntry
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		var data []byte
		if hdr.Typeflag == tar.TypeReg || hdr.Typeflag == tar.TypeRegA {
			data, err = io.ReadAll(tr)
			if err != nil {
				return nil, err
			}
		}
		cp := *hdr
		entries = append(entries, tarEntry{hdr: &cp, body: data})
	}
	return entries, nil
}

func writeTgz(entries []tarEntry) ([]byte, error) {
	var buf bytes.Buffer
	gz, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		return nil, err
	}
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		e.hdr.Size = int64(len(e.body))
		if err := tw.WriteHeader(e.hdr); err != nil {
			return nil, err
		}
		if len(e.body) > 0 {
			if _, err := tw.Write(e.body); err != nil {
				return nil, err
			}
		}
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func isAppExecutable(name string) bool {
	n := strings.TrimPrefix(strings.ReplaceAll(name, "\\", "/"), "./")
	return strings.HasPrefix(n, "server/") || strings.HasSuffix(n, ".cgi") || strings.HasSuffix(n, ".sh")
}

func isOuterExecutable(name string) bool {
	n := strings.TrimPrefix(strings.ReplaceAll(name, "\\", "/"), "./")
	return strings.HasPrefix(n, "cmd/")
}

func main() {
	fpkPath := flag.String("fpk", "", "Path to .fpk file to normalize POSIX permissions")
	flag.Parse()
	if *fpkPath == "" {
		panic("--fpk is required")
	}

	outerRaw, err := os.ReadFile(*fpkPath)
	if err != nil {
		panic(err)
	}
	outerEntries, err := readTgz(outerRaw)
	if err != nil {
		panic(fmt.Errorf("read outer fpk: %w", err))
	}

	var newAppTgzMD5 string
	for i := range outerEntries {
		e := &outerEntries[i]
		name := strings.TrimPrefix(strings.ReplaceAll(e.hdr.Name, "\\", "/"), "./")
		e.hdr.Uid = 0
		e.hdr.Gid = 0
		e.hdr.Uname = "root"
		e.hdr.Gname = "root"

		if e.hdr.Typeflag == tar.TypeDir {
			e.hdr.Mode = 0755
			continue
		}

		if name == "app.tgz" {
			appEntries, err := readTgz(e.body)
			if err != nil {
				panic(fmt.Errorf("read inner app.tgz: %w", err))
			}
			for j := range appEntries {
				ae := &appEntries[j]
				ae.hdr.Uid = 0
				ae.hdr.Gid = 0
				ae.hdr.Uname = "root"
				ae.hdr.Gname = "root"
				if ae.hdr.Typeflag == tar.TypeDir {
					ae.hdr.Mode = 0755
				} else if isAppExecutable(ae.hdr.Name) {
					ae.hdr.Mode = 0755
				} else {
					ae.hdr.Mode = 0644
				}
			}
			fixedAppTgz, err := writeTgz(appEntries)
			if err != nil {
				panic(fmt.Errorf("write inner app.tgz: %w", err))
			}
			e.body = fixedAppTgz
			sum := md5.Sum(fixedAppTgz)
			newAppTgzMD5 = hex.EncodeToString(sum[:])
			e.hdr.Mode = 0644
			continue
		}

		if isOuterExecutable(name) {
			e.hdr.Mode = 0755
		} else {
			e.hdr.Mode = 0644
		}
	}

	if newAppTgzMD5 != "" {
		reChecksum := regexp.MustCompile(`(?m)^checksum\s*=\s*[0-9a-fA-F]+\s*$`)
		for i := range outerEntries {
			name := strings.TrimPrefix(strings.ReplaceAll(outerEntries[i].hdr.Name, "\\", "/"), "./")
			if name == "manifest" {
				txt := string(outerEntries[i].body)
				if reChecksum.MatchString(txt) {
					txt = reChecksum.ReplaceAllString(txt, "checksum                   = "+newAppTgzMD5)
				}
				outerEntries[i].body = []byte(txt)
			}
		}
	}

	fixedOuter, err := writeTgz(outerEntries)
	if err != nil {
		panic(fmt.Errorf("write outer fpk: %w", err))
	}
	if err := os.WriteFile(*fpkPath, fixedOuter, 0644); err != nil {
		panic(err)
	}
	fmt.Printf("Normalized POSIX permissions & updated checksum=%s\n", newAppTgzMD5)
}

package vault

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

var ignoredDirNames = map[string]bool{
	".obsidian":   true,
	".stfolder":   true,
	".stversions": true,
	".trash":      true,
	".git":        true,
	".svn":        true,
	"node_modules": true,
}

var ignoredFileNames = map[string]bool{
	".ds_store": true,
	"thumbs.db": true,
	".hidden":   true,
}

var imageExtensions = map[string]bool{
	".png":  true,
	".jpg":  true,
	".jpeg": true,
	".gif":  true,
	".webp": true,
	".svg":  true,
	".bmp":  true,
	".avif": true,
}

type CandidateVault struct {
	Name        string `json:"name"`
	Path        string `json:"path"`
	HasObsidian bool   `json:"hasObsidian"`
	NoteCount   int    `json:"noteCount"`
	Writable    bool   `json:"writable"`
}

type DirEntryInfo struct {
	Name        string `json:"name"`
	Path        string `json:"path"`
	IsVault     bool   `json:"isVault"`
	Readable    bool   `json:"readable"`
	Writable    bool   `json:"writable"`
}

type TreeNode struct {
	Name     string      `json:"name"`
	Path     string      `json:"path"` // Vault-relative forward-slash path
	Type     string      `json:"type"` // "folder" | "note" | "image" | "file"
	ModTime  int64       `json:"modTime,omitempty"`
	Size     int64       `json:"size,omitempty"`
	Children []*TreeNode `json:"children,omitempty"`
}

type Backlink struct {
	SourcePath  string `json:"sourcePath"`
	SourceTitle string `json:"sourceTitle"`
	Line        int    `json:"line"`
	Snippet     string `json:"snippet"`
}

type SearchMatch struct {
	Path      string   `json:"path"`
	Title     string   `json:"title"`
	Score     int      `json:"score"`
	Snippets  []string `json:"snippets"`
	FirstLine int      `json:"firstLine"`
}

type VaultSummary struct {
	Tree            []*TreeNode      `json:"tree"`
	NoteCount       int              `json:"noteCount"`
	AttachmentCount int              `json:"attachmentCount"`
	Writable        bool             `json:"writable"`
	Tags            map[string]int   `json:"tags"`
	AllNotes        []string         `json:"allNotes"`
}

type obsidianAppJSON struct {
	AttachmentFolderPath string `json:"attachmentFolderPath"`
}

// IsDirWritable checks if the current process can create files in dirPath without leaving artifacts.
func IsDirWritable(dirPath string) bool {
	f, err := os.CreateTemp(dirPath, ".fnos-perm-check-*")
	if err != nil {
		return false
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return true
}

// DiscoverRoots returns accessible root directories provided by fnOS data-share / environment.
func DiscoverRoots(appRoot string) []string {
	seen := make(map[string]bool)
	var roots []string

	addIfReadable := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" {
			return
		}
		clean := filepath.Clean(p)
		if seen[clean] {
			return
		}
		info, err := os.Stat(clean)
		if err != nil || !info.IsDir() {
			return
		}
		if _, err := os.ReadDir(clean); err != nil {
			return
		}
		seen[clean] = true
		roots = append(roots, clean)
	}

	if envPaths := os.Getenv("TRIM_DATA_SHARE_PATHS"); envPaths != "" {
		for _, p := range strings.Split(envPaths, ":") {
			addIfReadable(p)
		}
	}

	shareDirs := []string{"/var/apps/obsidian/shares"}
	if appRoot != "" {
		shareDirs = append(shareDirs, filepath.Join(appRoot, "shares"), filepath.Join(appRoot, "share"))
	}
	for _, sd := range shareDirs {
		entries, err := os.ReadDir(sd)
		if err != nil {
			continue
		}
		for _, e := range entries {
			full := filepath.Join(sd, e.Name())
			if resolved, err := filepath.EvalSymlinks(full); err == nil {
				addIfReadable(resolved)
			} else {
				addIfReadable(full)
			}
		}
	}

	// Also probe standard fnOS volumes /vol1..9 in case any top-level or user folder is directly readable
	for i := 1; i <= 9; i++ {
		vol := fmt.Sprintf("/vol%d", i)
		addIfReadable(vol)
	}

	sort.Strings(roots)
	return roots
}

// ScanCandidates scans given root paths up to depth 3 to auto-detect Obsidian vaults.
func ScanCandidates(roots []string) []CandidateVault {
	seen := make(map[string]bool)
	var out []CandidateVault

	var walk func(dir string, depth int)
	walk = func(dir string, depth int) {
		if depth > 3 {
			return
		}
		clean := filepath.Clean(dir)
		if seen[clean] {
			return
		}
		entries, err := os.ReadDir(clean)
		if err != nil {
			return
		}
		seen[clean] = true

		hasObs := false
		mdCount := 0
		var subDirs []string
		for _, e := range entries {
			name := e.Name()
			if name == ".obsidian" && e.IsDir() {
				hasObs = true
				continue
			}
			if strings.HasPrefix(name, ".") || ignoredDirNames[strings.ToLower(name)] {
				continue
			}
			if e.IsDir() {
				subDirs = append(subDirs, filepath.Join(clean, name))
			} else if strings.HasSuffix(strings.ToLower(name), ".md") {
				mdCount++
			}
		}

		if hasObs {
			out = append(out, CandidateVault{
				Name:        filepath.Base(clean),
				Path:        clean,
				HasObsidian: true,
				NoteCount:   countMarkdownQuick(clean, 2000),
				Writable:    IsDirWritable(clean),
			})
			return
		}
		if mdCount >= 3 && depth > 0 {
			out = append(out, CandidateVault{
				Name:        filepath.Base(clean),
				Path:        clean,
				HasObsidian: false,
				NoteCount:   countMarkdownQuick(clean, 2000),
				Writable:    IsDirWritable(clean),
			})
		}

		for _, sub := range subDirs {
			walk(sub, depth+1)
		}
	}

	for _, r := range roots {
		walk(r, 0)
	}
	return out
}

func countMarkdownQuick(root string, capLimit int) int {
	count := 0
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if p != root && (strings.HasPrefix(d.Name(), ".") || ignoredDirNames[strings.ToLower(d.Name())]) {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(strings.ToLower(d.Name()), ".md") {
			count++
			if count >= capLimit {
				return io.EOF
			}
		}
		return nil
	})
	return count
}

// BrowseDirectory lists subdirectories of a user-specified path for interactive Vault picking.
func BrowseDirectory(dirPath string) (string, bool, bool, []DirEntryInfo, error) {
	dirPath = strings.TrimSpace(dirPath)
	if dirPath == "" {
		return "", false, false, nil, errors.New("请输入要浏览的飞牛目录路径")
	}
	clean := filepath.Clean(dirPath)
	info, err := os.Stat(clean)
	if err != nil {
		if os.IsPermission(err) {
			return clean, false, false, nil, fmt.Errorf("无权限访问「%s」，请先在飞牛「应用中心 -> Obsidian -> 应用设置 -> 文件夹权限」中添加该目录的读写权限", clean)
		}
		if os.IsNotExist(err) {
			return clean, false, false, nil, fmt.Errorf("路径不存在：「%s」", clean)
		}
		return clean, false, false, nil, err
	}
	if !info.IsDir() {
		return clean, false, false, nil, errors.New("指定的路径不是文件夹")
	}

	entries, err := os.ReadDir(clean)
	if err != nil {
		if os.IsPermission(err) {
			return clean, false, false, nil, fmt.Errorf("无读取权限：「%s」，请在飞牛「应用设置 -> 文件夹权限」中为 Obsidian 授权该文件夹", clean)
		}
		return clean, false, false, nil, err
	}

	isSelfVault := false
	var subDirs []DirEntryInfo
	for _, e := range entries {
		name := e.Name()
		if name == ".obsidian" && e.IsDir() {
			isSelfVault = true
			continue
		}
		if strings.HasPrefix(name, ".") || ignoredDirNames[strings.ToLower(name)] {
			continue
		}
		if !e.IsDir() {
			continue
		}
		subPath := filepath.Join(clean, name)
		_, subErr := os.ReadDir(subPath)
		hasObs := false
		if subErr == nil {
			if st, err := os.Stat(filepath.Join(subPath, ".obsidian")); err == nil && st.IsDir() {
				hasObs = true
			}
		}
		subDirs = append(subDirs, DirEntryInfo{
			Name:     name,
			Path:     subPath,
			IsVault:  hasObs,
			Readable: subErr == nil,
			Writable: subErr == nil && IsDirWritable(subPath),
		})
	}

	sort.Slice(subDirs, func(i, j int) bool {
		if subDirs[i].IsVault != subDirs[j].IsVault {
			return subDirs[i].IsVault
		}
		return strings.ToLower(subDirs[i].Name) < strings.ToLower(subDirs[j].Name)
	})

	return clean, isSelfVault, IsDirWritable(clean), subDirs, nil
}

// ValidateVaultDir ensures the vault directory exists and is readable.
func ValidateVaultDir(dirPath string) (string, bool, error) {
	clean := filepath.Clean(strings.TrimSpace(dirPath))
	info, err := os.Stat(clean)
	if err != nil {
		if os.IsPermission(err) {
			return "", false, fmt.Errorf("没有权限访问目录「%s」，请前往飞牛「应用设置 -> 文件夹权限」授权该目录读写权限", clean)
		}
		return "", false, fmt.Errorf("无法访问目录「%s」: %v", clean, err)
	}
	if !info.IsDir() {
		return "", false, errors.New("所选路径不是有效文件夹")
	}
	if _, err := os.ReadDir(clean); err != nil {
		return "", false, fmt.Errorf("无法读取目录内容「%s」，请检查飞牛文件夹权限设置", clean)
	}
	return clean, IsDirWritable(clean), nil
}

// SafeJoin resolves relPath inside vaultRoot and rejects any path traversal outside vaultRoot.
func SafeJoin(vaultRoot, relPath string) (string, string, error) {
	vaultClean := filepath.Clean(vaultRoot)
	relNorm := strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(relPath)), "/")
	if relNorm == "" || relNorm == "." {
		return vaultClean, "", nil
	}
	for _, seg := range strings.Split(relNorm, "/") {
		if seg == ".." {
			return "", "", errors.New("非法路径：禁止越级访问")
		}
	}
	joined := filepath.Clean(filepath.Join(vaultClean, filepath.FromSlash(relNorm)))
	relCheck, err := filepath.Rel(vaultClean, joined)
	if err != nil || strings.HasPrefix(relCheck, "..") {
		return "", "", errors.New("非法路径：超出当前 Vault 目录范围")
	}
	return joined, filepath.ToSlash(relCheck), nil
}

var (
	wikiLinkRe = regexp.MustCompile(`(!?)\[\[([^\[\]\n]+)\]\]`)
	tagRe      = regexp.MustCompile(`(?:^|[\s\(\[，。；：])#([\p{L}\p{N}_\-/]+)`)
	fenceRe    = regexp.MustCompile("^\\s*(```|~~~)")
)

// BuildSummary scans the active Vault to return its file tree, counts, tags, and note list.
func BuildSummary(vaultRoot string) (*VaultSummary, error) {
	rootClean, writable, err := ValidateVaultDir(vaultRoot)
	if err != nil {
		return nil, err
	}

	summary := &VaultSummary{
		Writable: writable,
		Tags:     make(map[string]int),
		AllNotes: []string{},
	}

	var buildDir func(absDir, relDir string) ([]*TreeNode, error)
	buildDir = func(absDir, relDir string) ([]*TreeNode, error) {
		entries, err := os.ReadDir(absDir)
		if err != nil {
			return nil, err
		}
		var nodes []*TreeNode
		for _, e := range entries {
			name := e.Name()
			lower := strings.ToLower(name)
			if strings.HasPrefix(name, ".") || ignoredDirNames[lower] || ignoredFileNames[lower] {
				continue
			}
			childRel := name
			if relDir != "" {
				childRel = relDir + "/" + name
			}
			childAbs := filepath.Join(absDir, name)

			if e.IsDir() {
				children, err := buildDir(childAbs, childRel)
				if err != nil {
					continue
				}
				nodes = append(nodes, &TreeNode{
					Name:     name,
					Path:     childRel,
					Type:     "folder",
					Children: children,
				})
				continue
			}

			info, _ := e.Info()
			var mtime, size int64
			if info != nil {
				mtime = info.ModTime().Unix()
				size = info.Size()
			}

			ext := strings.ToLower(filepath.Ext(name))
			nodeType := "file"
			if ext == ".md" {
				nodeType = "note"
				summary.NoteCount++
				summary.AllNotes = append(summary.AllNotes, childRel)
				collectTagsFromFile(childAbs, summary.Tags)
			} else if imageExtensions[ext] {
				nodeType = "image"
				summary.AttachmentCount++
			} else {
				summary.AttachmentCount++
			}

			nodes = append(nodes, &TreeNode{
				Name:    name,
				Path:    childRel,
				Type:    nodeType,
				ModTime: mtime,
				Size:    size,
			})
		}

		sort.Slice(nodes, func(i, j int) bool {
			iFolder := nodes[i].Type == "folder"
			jFolder := nodes[j].Type == "folder"
			if iFolder != jFolder {
				return iFolder
			}
			return strings.ToLower(nodes[i].Name) < strings.ToLower(nodes[j].Name)
		})
		return nodes, nil
	}

	tree, err := buildDir(rootClean, "")
	if err != nil {
		return nil, err
	}
	summary.Tree = tree
	sort.Strings(summary.AllNotes)
	return summary, nil
}

func extractFrontmatterTags(lines []string) []string {
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return nil
	}
	endIdx := -1
	for i := 1; i < len(lines) && i < 80; i++ {
		tr := strings.TrimSpace(lines[i])
		if tr == "---" || tr == "..." {
			endIdx = i
			break
		}
	}
	if endIdx < 0 {
		return nil
	}
	var out []string
	inTagsList := false
	cleanTag := func(raw string) string {
		s := strings.TrimSpace(raw)
		s = strings.Trim(s, `"'`)
		s = strings.TrimPrefix(s, "#")
		s = strings.TrimSpace(s)
		return s
	}
	for i := 1; i < endIdx; i++ {
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if inTagsList {
			if strings.HasPrefix(trimmed, "-") {
				val := strings.TrimSpace(strings.TrimPrefix(trimmed, "-"))
				if t := cleanTag(val); t != "" && !isAllHexOrDigits(t) {
					out = append(out, t)
				}
				continue
			}
			// Non-indented or new key ends the list
			if !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t") {
				inTagsList = false
			} else {
				continue
			}
		}
		colonIdx := strings.IndexByte(line, ':')
		if colonIdx < 0 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(line[:colonIdx]))
		if key != "tags" && key != "tag" {
			continue
		}
		rest := strings.TrimSpace(line[colonIdx+1:])
		if rest == "" {
			inTagsList = true
			continue
		}
		if strings.HasPrefix(rest, "[") && strings.HasSuffix(rest, "]") {
			inner := rest[1 : len(rest)-1]
			for _, part := range strings.Split(inner, ",") {
				if t := cleanTag(part); t != "" && !isAllHexOrDigits(t) {
					out = append(out, t)
				}
			}
		} else if strings.Contains(rest, ",") {
			for _, part := range strings.Split(rest, ",") {
				if t := cleanTag(part); t != "" && !isAllHexOrDigits(t) {
					out = append(out, t)
				}
			}
		} else {
			for _, part := range strings.Fields(rest) {
				if t := cleanTag(part); t != "" && !isAllHexOrDigits(t) {
					out = append(out, t)
				}
			}
		}
	}
	return out
}

func extractTagsFromContent(content string) []string {
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	seen := make(map[string]bool)
	var out []string
	add := func(t string) {
		if t == "" || isAllHexOrDigits(t) || seen[t] {
			return
		}
		seen[t] = true
		out = append(out, t)
	}

	for _, t := range extractFrontmatterTags(lines) {
		add(t)
	}

	inFence := false
	inFrontmatter := false
	for idx, line := range lines {
		trimmed := strings.TrimSpace(line)
		if idx == 0 && trimmed == "---" {
			inFrontmatter = true
			continue
		}
		if inFrontmatter {
			if trimmed == "---" || trimmed == "..." {
				inFrontmatter = false
			}
			continue
		}
		if fenceRe.MatchString(line) {
			inFence = !inFence
			continue
		}
		if inFence {
			continue
		}
		matches := tagRe.FindAllStringSubmatch(line, -1)
		for _, m := range matches {
			add(m[1])
		}
	}
	return out
}

func collectTagsFromFile(absPath string, tags map[string]int) {
	raw, err := os.ReadFile(absPath)
	if err != nil || len(raw) > 2*1024*1024 {
		return
	}
	for _, t := range extractTagsFromContent(string(raw)) {
		tags[t]++
	}
}

func isAllHexOrDigits(s string) bool {
	if len(s) == 0 {
		return true
	}
	allDigits := true
	for _, r := range s {
		if r < '0' || r > '9' {
			allDigits = false
			break
		}
	}
	if allDigits {
		return true
	}
	if len(s) == 3 || len(s) == 6 {
		allHex := true
		for _, r := range s {
			if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F')) {
				allHex = false
				break
			}
		}
		if allHex {
			return true
		}
	}
	return false
}

// ParseWikiTarget splits "Note#Heading|Alias" into targetPath ("Note"), heading ("Heading"), alias ("Alias").
func ParseWikiTarget(raw string) (target, heading, alias string) {
	part := raw
	if idx := strings.Index(part, "|"); idx >= 0 {
		alias = strings.TrimSpace(part[idx+1:])
		part = part[:idx]
	}
	if idx := strings.Index(part, "#"); idx >= 0 {
		heading = strings.TrimSpace(part[idx+1:])
		part = part[:idx]
	}
	target = strings.TrimSpace(part)
	return
}

// ResolveWikiNote resolves an Obsidian [[target]] link to an existing Vault-relative .md path.
func ResolveWikiNote(vaultRoot, rawTarget, fromNoteRel string) (string, string, bool) {
	target, heading, _ := ParseWikiTarget(rawTarget)
	if decoded, err := url.PathUnescape(target); err == nil {
		target = decoded
	}
	target = strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(target)), "/")
	if target == "" {
		return fromNoteRel, heading, fromNoteRel != ""
	}

	targetNoExt := strings.TrimSuffix(target, ".md")
	targetWithExt := targetNoExt + ".md"

	// 1. Direct path from vault root
	if abs, rel, err := SafeJoin(vaultRoot, targetWithExt); err == nil {
		if st, err := os.Stat(abs); err == nil && !st.IsDir() {
			return rel, heading, true
		}
	}

	// 2. Relative to current note directory
	if fromNoteRel != "" {
		baseDir := filepath.ToSlash(filepath.Dir(filepath.FromSlash(fromNoteRel)))
		if baseDir != "." && baseDir != "" {
			cand := baseDir + "/" + targetWithExt
			if abs, rel, err := SafeJoin(vaultRoot, cand); err == nil {
				if st, err := os.Stat(abs); err == nil && !st.IsDir() {
					return rel, heading, true
				}
			}
		}
	}

	// 3. Vault-wide case-insensitive suffix / basename match (Obsidian shortest-path resolution)
	wantLower := strings.ToLower(targetWithExt)
	wantBaseLower := strings.ToLower(filepath.Base(targetWithExt))
	var bestMatch string

	_ = filepath.WalkDir(vaultRoot, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if p != vaultRoot && (strings.HasPrefix(d.Name(), ".") || ignoredDirNames[strings.ToLower(d.Name())]) {
				return filepath.SkipDir
			}
			return nil
		}
		nameLower := strings.ToLower(d.Name())
		if !strings.HasSuffix(nameLower, ".md") {
			return nil
		}
		rel, err := filepath.Rel(vaultRoot, p)
		if err != nil {
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		relLower := strings.ToLower(relSlash)

		if relLower == wantLower || strings.HasSuffix(relLower, "/"+wantLower) {
			bestMatch = relSlash
			return io.EOF
		}
		if nameLower == wantBaseLower {
			if bestMatch == "" || len(relSlash) < len(bestMatch) {
				bestMatch = relSlash
			}
		}
		return nil
	})

	if bestMatch != "" {
		return bestMatch, heading, true
	}
	return targetWithExt, heading, false
}

// ResolveAttachment resolves ![[image.png|400]] or ![](relative/path.png) to an absolute file path inside vaultRoot.
func ResolveAttachment(vaultRoot, rawTarget, fromNoteRel string) (string, string, error) {
	target, _, _ := ParseWikiTarget(rawTarget)
	if decoded, err := url.PathUnescape(target); err == nil {
		target = decoded
	}
	target = strings.TrimSpace(filepath.ToSlash(target))
	target = strings.TrimPrefix(target, "/")
	if target == "" {
		return "", "", errors.New("空附件路径")
	}

	// 1. Relative to current note folder (handles ./foo.png, ../foo.png, assets/foo.png)
	if fromNoteRel != "" {
		noteDir := filepath.Dir(filepath.Join(vaultRoot, filepath.FromSlash(fromNoteRel)))
		cand := filepath.Clean(filepath.Join(noteDir, filepath.FromSlash(target)))
		if rel, err := filepath.Rel(filepath.Clean(vaultRoot), cand); err == nil && !strings.HasPrefix(rel, "..") {
			if st, err := os.Stat(cand); err == nil && !st.IsDir() {
				return cand, filepath.ToSlash(rel), nil
			}
		}
	}

	// 2. Direct from vault root
	if abs, rel, err := SafeJoin(vaultRoot, target); err == nil {
		if st, err := os.Stat(abs); err == nil && !st.IsDir() {
			return abs, rel, nil
		}
	}

	// 3. Vault-wide filename / suffix lookup (core Obsidian attachment resolution behavior)
	wantLower := strings.ToLower(target)
	wantBaseLower := strings.ToLower(filepath.Base(target))
	var matchedAbs, matchedRel string

	_ = filepath.WalkDir(vaultRoot, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if p != vaultRoot && (strings.HasPrefix(d.Name(), ".") || ignoredDirNames[strings.ToLower(d.Name())]) {
				return filepath.SkipDir
			}
			return nil
		}
		nameLower := strings.ToLower(d.Name())
		rel, err := filepath.Rel(vaultRoot, p)
		if err != nil {
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		relLower := strings.ToLower(relSlash)

		if relLower == wantLower || strings.HasSuffix(relLower, "/"+wantLower) {
			matchedAbs = p
			matchedRel = relSlash
			return io.EOF
		}
		if nameLower == wantBaseLower && matchedAbs == "" {
			matchedAbs = p
			matchedRel = relSlash
		}
		return nil
	})

	if matchedAbs != "" {
		return matchedAbs, matchedRel, nil
	}
	return "", "", os.ErrNotExist
}

// FindBacklinks finds all .md files in vaultRoot that contain a [[WikiLink]] pointing to targetNoteRel.
func FindBacklinks(vaultRoot, targetNoteRel string) []Backlink {
	targetNoteRel = filepath.ToSlash(targetNoteRel)
	targetBase := strings.TrimSuffix(filepath.Base(targetNoteRel), ".md")
	targetNoExt := strings.TrimSuffix(targetNoteRel, ".md")

	targetBaseLower := strings.ToLower(targetBase)
	targetNoExtLower := strings.ToLower(targetNoExt)

	var results []Backlink

	_ = filepath.WalkDir(vaultRoot, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if p != vaultRoot && (strings.HasPrefix(d.Name(), ".") || ignoredDirNames[strings.ToLower(d.Name())]) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(strings.ToLower(d.Name()), ".md") {
			return nil
		}
		rel, err := filepath.Rel(vaultRoot, p)
		if err != nil {
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		if strings.EqualFold(relSlash, targetNoteRel) {
			return nil
		}

		raw, err := os.ReadFile(p)
		if err != nil || len(raw) > 2*1024*1024 {
			return nil
		}
		content := string(raw)
		if !strings.Contains(strings.ToLower(content), targetBaseLower) {
			return nil
		}

		lines := strings.Split(content, "\n")
		for idx, line := range lines {
			matches := wikiLinkRe.FindAllStringSubmatch(line, -1)
			for _, m := range matches {
				linkTarget, _, _ := ParseWikiTarget(m[2])
				linkNoExt := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(filepath.ToSlash(linkTarget)), ".md"))
				if linkNoExt == targetBaseLower || linkNoExt == targetNoExtLower || strings.HasSuffix(targetNoExtLower, "/"+linkNoExt) {
					results = append(results, Backlink{
						SourcePath:  relSlash,
						SourceTitle: strings.TrimSuffix(filepath.Base(relSlash), ".md"),
						Line:        idx + 1,
						Snippet:     truncateRunes(strings.TrimSpace(line), 140),
					})
					break
				}
			}
		}
		return nil
	})

	sort.Slice(results, func(i, j int) bool {
		return strings.ToLower(results[i].SourceTitle) < strings.ToLower(results[j].SourceTitle)
	})
	return results
}

// SearchVault searches note titles, paths, and Markdown content across vaultRoot.
func SearchVault(vaultRoot, query string) ([]SearchMatch, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return []SearchMatch{}, nil
	}
	terms := strings.Fields(strings.ToLower(q))

	var matches []SearchMatch
	_ = filepath.WalkDir(vaultRoot, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if p != vaultRoot && (strings.HasPrefix(d.Name(), ".") || ignoredDirNames[strings.ToLower(d.Name())]) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(strings.ToLower(d.Name()), ".md") {
			return nil
		}
		rel, err := filepath.Rel(vaultRoot, p)
		if err != nil {
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		title := strings.TrimSuffix(d.Name(), ".md")
		titleLower := strings.ToLower(title)
		pathLower := strings.ToLower(relSlash)

		raw, err := os.ReadFile(p)
		if err != nil || len(raw) > 4*1024*1024 {
			return nil
		}
		content := string(raw)
		contentLower := strings.ToLower(content)
		var noteTagsLower []string
		tagsLoaded := false
		matchTagTerm := func(want string) bool {
			if !tagsLoaded {
				tagsLoaded = true
				for _, nt := range extractTagsFromContent(content) {
					noteTagsLower = append(noteTagsLower, strings.ToLower(nt))
				}
			}
			for _, nt := range noteTagsLower {
				if nt == want || strings.HasPrefix(nt, want+"/") {
					return true
				}
			}
			return false
		}

		matchedByTag := false
		for _, term := range terms {
			if strings.HasPrefix(term, "#") && len(term) > 1 {
				want := term[1:]
				if !matchTagTerm(want) && !strings.Contains(contentLower, term) {
					return nil
				}
				matchedByTag = true
			} else if !strings.Contains(pathLower, term) && !strings.Contains(contentLower, term) {
				return nil
			}
		}

		score := 0
		for _, term := range terms {
			if strings.HasPrefix(term, "#") && len(term) > 1 {
				if matchTagTerm(term[1:]) {
					score += 40
				}
			} else if titleLower == term {
				score += 100
			} else if strings.Contains(titleLower, term) {
				score += 50
			} else if strings.Contains(pathLower, term) {
				score += 25
			}
		}

		var snippets []string
		firstLine := 0
		lines := strings.Split(content, "\n")
		for idx, line := range lines {
			ll := strings.ToLower(line)
			hit := false
			for _, term := range terms {
				if strings.Contains(ll, term) {
					hit = true
					score += 3
				} else if strings.HasPrefix(term, "#") && len(term) > 1 && idx < 40 && strings.Contains(ll, term[1:]) {
					hit = true
					score += 2
				}
			}
			if hit {
				if firstLine == 0 {
					firstLine = idx + 1
				}
				if len(snippets) < 3 {
					snippets = append(snippets, fmt.Sprintf("L%d: %s", idx+1, truncateRunes(strings.TrimSpace(line), 130)))
				}
			}
		}
		if matchedByTag && len(snippets) == 0 && len(noteTagsLower) > 0 {
			snippets = append(snippets, "标签: #"+strings.Join(noteTagsLower, " #"))
		}

		matches = append(matches, SearchMatch{
			Path:      relSlash,
			Title:     title,
			Score:     score,
			Snippets:  snippets,
			FirstLine: firstLine,
		})
		return nil
	})

	sort.Slice(matches, func(i, j int) bool {
		if matches[i].Score != matches[j].Score {
			return matches[i].Score > matches[j].Score
		}
		return strings.ToLower(matches[i].Title) < strings.ToLower(matches[j].Title)
	})
	if len(matches) > 80 {
		matches = matches[:80]
	}
	return matches, nil
}

// SavePastedAttachment stores an uploaded/pasted image respecting .obsidian/app.json attachmentFolderPath.
func SavePastedAttachment(vaultRoot, noteRelPath, origName string, data io.Reader) (savedRelPath string, markdownEmbed string, err error) {
	ext := strings.ToLower(filepath.Ext(origName))
	if ext == "" {
		ext = ".png"
	}

	destRelDir := resolveObsidianAttachmentDir(vaultRoot, noteRelPath)
	destAbsDir, cleanRelDir, err := SafeJoin(vaultRoot, destRelDir)
	if err != nil {
		return "", "", err
	}
	if err := os.MkdirAll(destAbsDir, 0755); err != nil {
		if os.IsPermission(err) {
			return "", "", errors.New("没有写入权限，请在飞牛「应用设置 -> 文件夹权限」中为该目录勾选「读写」权限")
		}
		return "", "", err
	}

	baseName := strings.TrimSuffix(filepath.Base(origName), filepath.Ext(origName))
	if baseName == "" || baseName == "image" || baseName == "blob" {
		baseName = "Pasted image " + time.Now().Format("20060102150405")
	}
	baseName = sanitizeFileName(baseName)
	fileName := baseName + ext
	targetAbs := filepath.Join(destAbsDir, fileName)

	for counter := 1; ; counter++ {
		if _, err := os.Stat(targetAbs); errors.Is(err, os.ErrNotExist) {
			break
		}
		fileName = fmt.Sprintf("%s_%d%s", baseName, counter, ext)
		targetAbs = filepath.Join(destAbsDir, fileName)
	}

	f, err := os.OpenFile(targetAbs, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644)
	if err != nil {
		if os.IsPermission(err) {
			return "", "", errors.New("写入附件失败：请检查飞牛应用文件夹读写权限")
		}
		return "", "", err
	}
	defer f.Close()

	if _, err := io.Copy(f, io.LimitReader(data, 50*1024*1024)); err != nil {
		return "", "", err
	}

	if cleanRelDir != "" {
		savedRelPath = cleanRelDir + "/" + fileName
	} else {
		savedRelPath = fileName
	}
	return savedRelPath, fmt.Sprintf("![[%s]]", fileName), nil
}

func resolveObsidianAttachmentDir(vaultRoot, noteRelPath string) string {
	appCfgPath := filepath.Join(vaultRoot, ".obsidian", "app.json")
	var appCfg obsidianAppJSON
	if raw, err := os.ReadFile(appCfgPath); err == nil {
		_ = json.Unmarshal(raw, &appCfg)
	}

	noteDir := ""
	if noteRelPath != "" {
		d := filepath.ToSlash(filepath.Dir(filepath.FromSlash(noteRelPath)))
		if d != "." {
			noteDir = d
		}
	}

	folder := strings.TrimSpace(appCfg.AttachmentFolderPath)
	switch {
	case folder == "" || folder == "/":
		return ""
	case folder == "./" || folder == ".":
		return noteDir
	case strings.HasPrefix(folder, "./"):
		sub := strings.TrimPrefix(folder, "./")
		if noteDir != "" {
			return noteDir + "/" + sub
		}
		return sub
	default:
		return strings.TrimPrefix(filepath.ToSlash(folder), "/")
	}
}

func sanitizeFileName(name string) string {
	replacer := strings.NewReplacer(
		"/", "_", "\\", "_", ":", "_", "*", "_",
		"?", "_", "\"", "_", "<", "_", ">", "_", "|", "_",
	)
	out := strings.TrimSpace(replacer.Replace(name))
	if out == "" {
		return "Untitled"
	}
	return out
}

func truncateRunes(s string, maxRunes int) string {
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	return string(runes[:maxRunes]) + "..."
}

type AppearanceInfo struct {
	HasObsidian       bool     `json:"hasObsidian"`
	CSSTheme          string   `json:"cssTheme"`
	ThemeMode         string   `json:"themeMode"` // "dark" | "light" | ""
	AccentColor       string   `json:"accentColor"`
	BaseFontSize      int      `json:"baseFontSize"`
	EnabledSnippets   []string `json:"enabledSnippets"`
	AvailableThemes   []string `json:"availableThemes"`
	AvailableSnippets []string `json:"availableSnippets"`
}

type obsidianAppearanceJSON struct {
	CSSTheme           string   `json:"cssTheme"`
	Theme              string   `json:"theme"`
	AccentColor        string   `json:"accentColor"`
	BaseFontSize       int      `json:"baseFontSize"`
	EnabledCSSSnippets []string `json:"enabledCssSnippets"`
}

// ReadAppearance inspects .obsidian/appearance.json, themes/, and snippets/ inside vaultRoot.
func ReadAppearance(vaultRoot string) (*AppearanceInfo, error) {
	rootClean, _, err := ValidateVaultDir(vaultRoot)
	if err != nil {
		return nil, err
	}
	info := &AppearanceInfo{
		EnabledSnippets:   []string{},
		AvailableThemes:   []string{},
		AvailableSnippets: []string{},
	}

	obsDir := filepath.Join(rootClean, ".obsidian")
	if st, err := os.Stat(obsDir); err != nil || !st.IsDir() {
		return info, nil
	}
	info.HasObsidian = true

	// Parse appearance.json if present
	appPath := filepath.Join(obsDir, "appearance.json")
	if raw, err := os.ReadFile(appPath); err == nil && len(raw) <= 512*1024 {
		var cfg obsidianAppearanceJSON
		if err := json.Unmarshal(raw, &cfg); err == nil {
			info.CSSTheme = strings.TrimSpace(cfg.CSSTheme)
			switch strings.ToLower(strings.TrimSpace(cfg.Theme)) {
			case "obsidian", "dark":
				info.ThemeMode = "dark"
			case "moonstone", "light":
				info.ThemeMode = "light"
			}
			info.AccentColor = strings.TrimSpace(cfg.AccentColor)
			if cfg.BaseFontSize >= 10 && cfg.BaseFontSize <= 32 {
				info.BaseFontSize = cfg.BaseFontSize
			}
			for _, sn := range cfg.EnabledCSSSnippets {
				sn = strings.TrimSpace(strings.TrimSuffix(sn, ".css"))
				if isSafeAppearanceName(sn) {
					info.EnabledSnippets = append(info.EnabledSnippets, sn)
				}
			}
		}
	}

	// List installed themes (.obsidian/themes/<name>/theme.css)
	themesDir := filepath.Join(obsDir, "themes")
	if entries, err := os.ReadDir(themesDir); err == nil {
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			name := e.Name()
			if !isSafeAppearanceName(name) {
				continue
			}
			if st, err := os.Stat(filepath.Join(themesDir, name, "theme.css")); err == nil && !st.IsDir() {
				info.AvailableThemes = append(info.AvailableThemes, name)
			}
		}
		sort.Strings(info.AvailableThemes)
	}

	// List installed CSS snippets (.obsidian/snippets/<name>.css)
	snippetsDir := filepath.Join(obsDir, "snippets")
	if entries, err := os.ReadDir(snippetsDir); err == nil {
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			fileName := e.Name()
			if !strings.HasSuffix(strings.ToLower(fileName), ".css") {
				continue
			}
			base := strings.TrimSuffix(fileName, filepath.Ext(fileName))
			if isSafeAppearanceName(base) {
				info.AvailableSnippets = append(info.AvailableSnippets, base)
			}
		}
		sort.Strings(info.AvailableSnippets)
	}

	return info, nil
}

// ResolveAppearanceCSS safely resolves a theme or snippet CSS file inside .obsidian.
func ResolveAppearanceCSS(vaultRoot, kind, name string) (string, error) {
	rootClean := filepath.Clean(vaultRoot)
	kind = strings.ToLower(strings.TrimSpace(kind))
	name = strings.TrimSpace(name)
	if kind == "snippet" {
		name = strings.TrimSuffix(name, ".css")
	}
	if !isSafeAppearanceName(name) {
		return "", errors.New("非法的样式名称")
	}

	var baseDir, target string
	switch kind {
	case "theme":
		baseDir = filepath.Join(rootClean, ".obsidian", "themes")
		target = filepath.Join(baseDir, name, "theme.css")
	case "snippet":
		baseDir = filepath.Join(rootClean, ".obsidian", "snippets")
		target = filepath.Join(baseDir, name+".css")
	default:
		return "", errors.New("不支持的样式类型")
	}

	rel, err := filepath.Rel(baseDir, filepath.Clean(target))
	if err != nil || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
		return "", errors.New("非法路径：禁止越级访问")
	}
	info, err := os.Stat(target)
	if err != nil || info.IsDir() {
		return "", os.ErrNotExist
	}
	if info.Size() > 5*1024*1024 {
		return "", errors.New("CSS 文件过大（超过 5MB）")
	}
	return target, nil
}

func isSafeAppearanceName(name string) bool {
	if name == "" || name == "." || name == ".." {
		return false
	}
	if strings.HasPrefix(name, ".") {
		return false
	}
	if strings.ContainsAny(name, `/\:*?"<>|`) || strings.Contains(name, "..") {
		return false
	}
	return true
}

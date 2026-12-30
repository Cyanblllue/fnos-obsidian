package vault_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"fnos-obsidian/internal/config"
	"fnos-obsidian/internal/vault"
)

func TestPasswordAndVaultResolution(t *testing.T) {
	tmpData := t.TempDir()
	store, err := config.LoadStore(tmpData)
	if err != nil {
		t.Fatalf("LoadStore: %v", err)
	}
	if store.HasPassword() {
		t.Fatal("expected no password initially")
	}
	if err := store.SetPassword("Obsidian#2026"); err != nil {
		t.Fatalf("SetPassword: %v", err)
	}
	if !store.VerifyPassword("Obsidian#2026") {
		t.Fatal("expected password verification to succeed")
	}
	if store.VerifyPassword("wrong") {
		t.Fatal("expected wrong password to fail")
	}

	// Build mock Obsidian vault
	vaultRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(vaultRoot, ".obsidian"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vaultRoot, ".obsidian", "app.json"), []byte(`{"attachmentFolderPath":"assets"}`), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(vaultRoot, "工作记录", "pics"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vaultRoot, "工作记录", "pics", "diagram.png"), []byte("PNGDATA"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vaultRoot, "首页.md"), []byte("# 首页\n参见 [[会议纪要#行动项|本周纪要]] 与 ![[diagram.png|400]]\n#运维\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vaultRoot, "工作记录", "会议纪要.md"), []byte("# 会议纪要\n## 行动项\n完成部署\n"), 0644); err != nil {
		t.Fatal(err)
	}

	// Path traversal rejection
	if _, _, err := vault.SafeJoin(vaultRoot, "../../etc/passwd"); err == nil {
		t.Fatal("expected SafeJoin to reject path traversal")
	}

	// WikiLink resolution
	resPath, heading, exists := vault.ResolveWikiNote(vaultRoot, "会议纪要#行动项|本周纪要", "首页.md")
	if !exists || resPath != "工作记录/会议纪要.md" || heading != "行动项" {
		t.Fatalf("unexpected ResolveWikiNote: path=%s heading=%s exists=%v", resPath, heading, exists)
	}

	// Vault-wide attachment resolution
	_, attRel, err := vault.ResolveAttachment(vaultRoot, "diagram.png|400", "首页.md")
	if err != nil || attRel != "工作记录/pics/diagram.png" {
		t.Fatalf("unexpected ResolveAttachment: rel=%s err=%v", attRel, err)
	}

	// Backlinks
	bls := vault.FindBacklinks(vaultRoot, "工作记录/会议纪要.md")
	if len(bls) != 1 || bls[0].SourcePath != "首页.md" {
		t.Fatalf("unexpected backlinks: %+v", bls)
	}

	// Pasted image attachment respecting .obsidian/app.json ("assets")
	savedRel, md, err := vault.SavePastedAttachment(vaultRoot, "工作记录/会议纪要.md", "image.png", bytes.NewReader([]byte("IMG")))
	if err != nil {
		t.Fatalf("SavePastedAttachment: %v", err)
	}
	if filepath.ToSlash(filepath.Dir(savedRel)) != "assets" || md == "" {
		t.Fatalf("unexpected saved attachment path=%s md=%s", savedRel, md)
	}
}

func TestAppearanceReadAndSecurity(t *testing.T) {
	vaultRoot := t.TempDir()
	obsDir := filepath.Join(vaultRoot, ".obsidian")
	if err := os.MkdirAll(filepath.Join(obsDir, "themes", "Minimal"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(obsDir, "snippets"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(obsDir, "appearance.json"), []byte(`{
		"cssTheme": "Minimal",
		"theme": "obsidian",
		"accentColor": "#ff6b6b",
		"baseFontSize": 16,
		"enabledCssSnippets": ["cards", "../escape"]
	}`), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(obsDir, "themes", "Minimal", "theme.css"), []byte("body { --color-accent: #ff6b6b; }"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(obsDir, "snippets", "cards.css"), []byte(".cards {} "), 0644); err != nil {
		t.Fatal(err)
	}

	info, err := vault.ReadAppearance(vaultRoot)
	if err != nil {
		t.Fatalf("ReadAppearance: %v", err)
	}
	if !info.HasObsidian || info.CSSTheme != "Minimal" || info.ThemeMode != "dark" || info.AccentColor != "#ff6b6b" || info.BaseFontSize != 16 {
		t.Fatalf("unexpected appearance info: %+v", info)
	}
	if len(info.EnabledSnippets) != 1 || info.EnabledSnippets[0] != "cards" {
		t.Fatalf("expected unsafe snippet filtered out, got: %+v", info.EnabledSnippets)
	}
	if len(info.AvailableThemes) != 1 || info.AvailableThemes[0] != "Minimal" {
		t.Fatalf("unexpected available themes: %+v", info.AvailableThemes)
	}
	if len(info.AvailableSnippets) != 1 || info.AvailableSnippets[0] != "cards" {
		t.Fatalf("unexpected available snippets: %+v", info.AvailableSnippets)
	}

	if _, err := vault.ResolveAppearanceCSS(vaultRoot, "theme", "Minimal"); err != nil {
		t.Fatalf("expected valid theme css: %v", err)
	}
	if _, err := vault.ResolveAppearanceCSS(vaultRoot, "snippet", "cards"); err != nil {
		t.Fatalf("expected valid snippet css: %v", err)
	}
	if _, err := vault.ResolveAppearanceCSS(vaultRoot, "snippet", "../appearance.json"); err == nil {
		t.Fatal("expected traversal snippet name to be rejected")
	}
	if _, err := vault.ResolveAppearanceCSS(vaultRoot, "theme", "../../etc"); err == nil {
		t.Fatal("expected traversal theme name to be rejected")
	}
}

func TestFrontmatterTagsAndSearch(t *testing.T) {
	vaultRoot := t.TempDir()
	noteList := "---\ntitle: 测试列表\ntags:\n  - 飞牛/NAS\n  - obsidian\n---\n\n正文没有井号标签。\n"
	noteInline := "---\ntags: [项目A, 记录]\n---\n\n正文包含 #行内标签 。\n"
	if err := os.WriteFile(filepath.Join(vaultRoot, "list.md"), []byte(noteList), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vaultRoot, "inline.md"), []byte(noteInline), 0644); err != nil {
		t.Fatal(err)
	}

	summary, err := vault.BuildSummary(vaultRoot)
	if err != nil {
		t.Fatalf("BuildSummary: %v", err)
	}
	for _, want := range []string{"飞牛/NAS", "obsidian", "项目A", "记录", "行内标签"} {
		if summary.Tags[want] != 1 {
			t.Fatalf("expected tag %q count 1, got %v", want, summary.Tags)
		}
	}

	matches, err := vault.SearchVault(vaultRoot, "#飞牛")
	if err != nil {
		t.Fatalf("SearchVault #飞牛: %v", err)
	}
	if len(matches) != 1 || matches[0].Path != "list.md" {
		t.Fatalf("expected list.md for #飞牛, got %+v", matches)
	}

	matches2, err := vault.SearchVault(vaultRoot, "#项目A")
	if err != nil {
		t.Fatalf("SearchVault #项目A: %v", err)
	}
	if len(matches2) != 1 || matches2[0].Path != "inline.md" {
		t.Fatalf("expected inline.md for #项目A, got %+v", matches2)
	}
}

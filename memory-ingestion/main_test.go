// Copyright 2026 Altaira Labs.
//
// SPDX-License-Identifier: Apache-2.0

package main

import "testing"

func TestTextLike(t *testing.T) {
	for _, name := range []string{"guide.md", "data.JSON", "notes.log", "records.csv"} {
		if !textLike(name) {
			t.Errorf("textLike(%q) = false, want true", name)
		}
	}
	for _, name := range []string{"photo.png", "archive.zip", "readme"} {
		if textLike(name) {
			t.Errorf("textLike(%q) = true, want false", name)
		}
	}
}

func TestLoadConfigRequiresCoreSettings(t *testing.T) {
	for _, name := range []string{"MEMORY_API_URL", "WORKSPACE_ID"} {
		t.Setenv(name, "")
	}
	if _, err := loadConfig(); err == nil {
		t.Fatal("loadConfig() succeeded without required settings")
	}
}

func TestHiddenSkipsDotSegments(t *testing.T) {
	for key, want := range map[string]bool{
		"switching.md": false, "manuals/switching.md": false,
		"..data/switching.md": true, "..2026_11_10_10_54_16.553700652/switching.md": true, ".hidden.md": true,
	} {
		if got := hidden(key); got != want {
			t.Errorf("hidden(%q) = %v, want %v", key, got, want)
		}
	}
}

func TestLoadConfigForgetNeedsOnlyCoreSettings(t *testing.T) {
	for _, name := range []string{"MEMORY_API_URL", "WORKSPACE_ID", "SOURCE_DIR", "FORGET_SOURCE", "MEMORY_SOURCE"} {
		t.Setenv(name, "")
	}
	t.Setenv("FORGET_SOURCE", "old")
	if _, err := loadConfig(); err == nil {
		t.Fatal("forget mode still needs MEMORY_API_URL and WORKSPACE_ID")
	}
	t.Setenv("MEMORY_API_URL", "http://memory")
	t.Setenv("WORKSPACE_ID", "ws")
	c, err := loadConfig()
	if err != nil || c.forgetSource != "old" || c.source != "intranet" {
		t.Fatalf("loadConfig = %+v, %v; want forget mode, default source intranet", c, err)
	}
}

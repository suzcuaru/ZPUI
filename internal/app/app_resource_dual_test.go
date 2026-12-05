package app

import "testing"

func TestRemoveHostLine(t *testing.T) {
	content := "youtube.com\r\nopenbot.run\nmysite.example\n"
	kept, removed := removeHostLine(content, "openbot.run")
	if !removed {
		t.Fatal("host not removed")
	}
	if hasHostLine(kept, "openbot.run") {
		t.Fatal("host still present after removal")
	}
	if !hasHostLine(kept, "youtube.com") || !hasHostLine(kept, "mysite.example") {
		t.Fatal("other hosts must survive removal")
	}

	if _, removed := removeHostLine(kept, "absent.example"); removed {
		t.Fatal("removal of absent host must report false")
	}

	// Сабдомен удаляет покрывающую родительскую запись.
	kept2, removed2 := removeHostLine(content, "cdn.openbot.run")
	if !removed2 || hasHostLine(kept2, "openbot.run") {
		t.Fatal("covering parent entry must be removed for subdomain host")
	}
	if !hasHostLine(kept2, "youtube.com") {
		t.Fatal("other hosts must survive parent removal")
	}
}

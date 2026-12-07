package skills

import "testing"

// add-native-skills: тело для каталога — вставки не исполняются даже у разрешённого скилла.
func TestStubBody(t *testing.T) {
	s := Skill{Name: "ver", ShellAllowed: true, Body: "a !`echo hi` b\n```\n!`date`\n```\n"}
	got := StubBody(s)
	want := "a " + ShellStub + " b\n```\n!`date`\n```\n"
	if got != want {
		t.Fatalf("StubBody:\n%q\nожидалось\n%q", got, want)
	}
}

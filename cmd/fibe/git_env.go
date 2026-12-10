package main

import "os"

// repoGitEnv — переменные git, указывающие на конкретный репозиторий:
// git rev-parse --local-env-vars без GIT_CONFIG_PARAMETERS и GIT_CONFIG_COUNT,
// с добавленными GIT_NAMESPACE, GIT_QUARANTINE_PATH и GIT_REFERENCE_BACKEND (design).
var repoGitEnv = []string{
	"GIT_ALTERNATE_OBJECT_DIRECTORIES",
	"GIT_COMMON_DIR",
	"GIT_CONFIG",
	"GIT_DIR",
	"GIT_GRAFT_FILE",
	"GIT_IMPLICIT_WORK_TREE",
	"GIT_INDEX_FILE",
	"GIT_NAMESPACE",
	"GIT_NO_REPLACE_OBJECTS",
	"GIT_OBJECT_DIRECTORY",
	"GIT_PREFIX",
	"GIT_QUARANTINE_PATH",
	"GIT_REFERENCE_BACKEND",
	"GIT_REPLACE_REF_BASE",
	"GIT_SHALLOW_FILE",
	"GIT_WORK_TREE",
}

// dropRepoGitEnv убирает адрес репозитория из окружения fibe,
// чтобы гейт и дочерний git работали со своим временным репозиторием.
func dropRepoGitEnv() {
	for _, name := range repoGitEnv {
		_ = os.Unsetenv(name)
	}
}

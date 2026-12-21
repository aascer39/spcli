package scoop

import (
	"os"
	"path/filepath"
)

// Filesystem hooks used by local queries. Tests replace them with spies that
// refuse UNC paths so that no test ever touches a real network share.
var (
	localStat     = os.Stat
	localLstat    = os.Lstat
	localReadFile = os.ReadFile
	localReadDir  = os.ReadDir
	localWalkDir  = filepath.WalkDir
)

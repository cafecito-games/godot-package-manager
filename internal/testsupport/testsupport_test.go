package testsupport

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCanSkipSymlinkFailure(t *testing.T) {
	missingPrivilege := &os.LinkError{Op: "symlink", Old: "target", New: "link", Err: errorPrivilegeNotHeld}
	cases := []struct {
		name                  string
		err                   error
		operatingSystem       string
		continuousIntegration bool
		want                  bool
	}{
		{"missing privilege on a Windows machine", missingPrivilege, "windows", false, true},
		{"missing privilege in Windows CI", missingPrivilege, "windows", true, false},
		{"another error on Windows", errors.New("disk full"), "windows", false, false},
		{"the same error number elsewhere", missingPrivilege, "linux", false, false},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			require.Equal(t, testCase.want,
				canSkipSymlinkFailure(testCase.err, testCase.operatingSystem, testCase.continuousIntegration))
		})
	}
}

func TestSymlinkCreatesALink(t *testing.T) {
	link := filepath.Join(t.TempDir(), "link")
	Symlink(t, "target", link)
	target, err := os.Readlink(link)
	require.NoError(t, err)
	require.Equal(t, "target", target)
}

func TestSetTemporaryDirectoryRedirectsNewTemporaryFiles(t *testing.T) {
	directory := t.TempDir()
	SetTemporaryDirectory(t, directory)
	created, err := os.MkdirTemp("", "probe-*")
	require.NoError(t, err)
	require.Equal(t, filepath.Clean(directory), filepath.Dir(created))
}

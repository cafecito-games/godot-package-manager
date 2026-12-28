package symlink

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"syscall"
)

// errorPrivilegeNotHeld is Windows' ERROR_PRIVILEGE_NOT_HELD, which creating a
// symlink returns without Developer Mode or administrator rights. os.Root
// returns it inside an *os.LinkError, so errors.Is finds it.
const errorPrivilegeNotHeld = syscall.Errno(1314)

// maxNamedLinks bounds how many links one warning names.
const maxNamedLinks = 3

// CreateLink creates a symlink inside root. It is a variable so tests can
// reproduce, on every host, a machine that does not allow creating symlinks.
var CreateLink = (*os.Root).Symlink

// isMissingPrivilege recognizes the error CreateLink returns on such a machine.
var isMissingPrivilege = func(err error) bool { return errors.Is(err, errorPrivilegeNotHeld) }

var (
	// ErrNotAllowed reports that this machine does not allow creating symlinks.
	ErrNotAllowed = errors.New("this machine does not allow creating symbolic links")
	// ErrTooManyEntries reports that copies would exceed Budget.Entries.
	ErrTooManyEntries = errors.New("copying symbolic links would exceed the maximum number of files")
	// ErrTooManyBytes reports that copies would exceed Budget.Bytes.
	ErrTooManyBytes = errors.New("copying symbolic links would exceed the maximum extracted size")
)

// Budget is how much copying symlinks may add to a tree. Links beneath the
// targets of other links can multiply a small tree without bound.
type Budget struct {
	Entries int
	Bytes   int64
}

func (b *Budget) spendEntry() error {
	if b.Entries <= 0 {
		return ErrTooManyEntries
	}
	b.Entries--
	return nil
}

// Fallback describes what Materialize did with symlinks it could not create.
// It is empty when the links were created.
type Fallback struct {
	Copied  []Entry
	Skipped []Entry // links whose targets are not in the tree
}

// Warnings describes the fallback to the user, one line for each kind of link.
func (f Fallback) Warnings() []string {
	var warnings []string
	if len(f.Copied) > 0 {
		warnings = append(warnings, fmt.Sprintf(
			"installed copies of %s, because this machine does not allow creating them: %s",
			countLinks(f.Copied), nameLinks(f.Copied)))
	}
	if len(f.Skipped) > 0 {
		warnings = append(warnings, fmt.Sprintf(
			"skipped %s with a target that is not in the installed addon: %s",
			countLinks(f.Skipped), nameLinks(f.Skipped)))
	}
	return warnings
}

func countLinks(links []Entry) string {
	if len(links) == 1 {
		return "1 symbolic link"
	}
	return fmt.Sprintf("%d symbolic links", len(links))
}

func nameLinks(links []Entry) string {
	named := links[:min(len(links), maxNamedLinks)]
	names := make([]string, 0, len(named)+1)
	for _, link := range named {
		names = append(names, fmt.Sprintf("%q", link.Path))
	}
	if remaining := len(links) - len(named); remaining > 0 {
		names = append(names, fmt.Sprintf("and %d more", remaining))
	}
	return strings.Join(names, ", ")
}

// Create validates the tree and creates all staged symlinks inside root using
// an *os.Root handle, so every path operation is kernel-bounded to root. If the
// machine does not allow symlinks, none are left behind and the error is
// ErrNotAllowed.
func (t *Tree) Create(root string) error {
	ordered, _, err := t.resolve()
	if err != nil || len(ordered) == 0 {
		return err
	}
	rootHandle, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer func() { _ = rootHandle.Close() }()
	return createLinks(rootHandle, ordered)
}

// Materialize is Create, except that where the machine does not allow symlinks
// it puts a copy of each link's target at the link's path, within budget. If it
// fails, copies may be left behind.
func (t *Tree) Materialize(root string, budget Budget) (Fallback, error) {
	ordered, resolved, err := t.resolve()
	if err != nil || len(ordered) == 0 {
		return Fallback{}, err
	}
	rootHandle, err := os.OpenRoot(root)
	if err != nil {
		return Fallback{}, err
	}
	defer func() { _ = rootHandle.Close() }()

	err = createLinks(rootHandle, ordered)
	if !errors.Is(err, ErrNotAllowed) {
		return Fallback{}, err
	}
	ordered, err = t.copyOrder(resolved)
	if err != nil {
		return Fallback{}, err
	}
	return t.copyTargets(rootHandle, ordered, resolved, budget)
}

func createLinks(root *os.Root, ordered []Entry) error {
	// The directories come first so that they exist even when no link does.
	for _, link := range ordered {
		if err := root.MkdirAll(filepath.FromSlash(path.Dir(link.Path)), 0o755); err != nil {
			return err
		}
	}
	for index, link := range ordered {
		err := CreateLink(root, filepath.FromSlash(link.Target), filepath.FromSlash(link.Path))
		if err == nil {
			continue
		}
		if !isMissingPrivilege(err) {
			return err
		}
		// Links made before the refusal are removed so that the copies are read
		// from, and written to, a tree without any.
		for _, attempted := range ordered[:index+1] {
			removeErr := root.Remove(filepath.FromSlash(attempted.Path))
			if removeErr != nil && !errors.Is(removeErr, fs.ErrNotExist) {
				return removeErr
			}
		}
		return ErrNotAllowed
	}
	return nil
}

// copyOrder sorts the links so that each one comes after every link beneath its
// target, whose copies it must include. Links it merely passes through do not
// matter, because resolved already looks past them. A link that would have to
// come before itself has no finite copy and is rejected.
func (t *Tree) copyOrder(resolved map[string]string) ([]Entry, error) {
	keys := make([]string, 0, len(t.linksByKey))
	for key := range t.linksByKey {
		keys = append(keys, key)
	}
	slices.Sort(keys)

	type visitState int
	const (
		active visitState = iota + 1
		done
	)
	states := make(map[string]visitState, len(keys))
	ordered := make([]Entry, 0, len(keys))

	var visit func(key string) error
	visit = func(key string) error {
		states[key] = active
		link := t.linksByKey[key]
		targetPrefix := foldKey(resolved[key]) + "/"
		if targetPrefix == "/" || strings.HasPrefix(key, targetPrefix) {
			return &Error{
				Path:   link.Path,
				Target: link.Target,
				Reason: "this machine does not allow creating symbolic links, and this one cannot be copied because its target contains the link itself",
			}
		}
		for _, nested := range keys[sort.SearchStrings(keys, targetPrefix):] {
			if !strings.HasPrefix(nested, targetPrefix) {
				break
			}
			switch states[nested] {
			case done:
				continue
			case active:
				return &Error{
					Path:   link.Path,
					Target: link.Target,
					Reason: fmt.Sprintf(
						"this machine does not allow creating symbolic links, and this one cannot be copied because its target and that of %q contain each other",
						t.linksByKey[nested].Path),
				}
			}
			if err := visit(nested); err != nil {
				return err
			}
		}
		states[key] = done
		ordered = append(ordered, link)
		return nil
	}
	for _, key := range keys {
		if states[key] == done {
			continue
		}
		if err := visit(key); err != nil {
			return nil, err
		}
	}
	return ordered, nil
}

func (t *Tree) copyTargets(root *os.Root, ordered []Entry, resolved map[string]string, budget Budget) (Fallback, error) {
	var fallback Fallback
	for _, link := range ordered {
		source := resolved[foldKey(link.Path)]
		// The tree is asked first, so that a target Windows cannot even name is
		// missing instead of an error.
		_, exists := t.occupied[foldKey(source)]
		if exists {
			// The tree ignores case, but the disk may not.
			_, err := root.Lstat(filepath.FromSlash(source))
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return Fallback{}, fmt.Errorf("reading the target of symbolic link %q: %w", link.Path, err)
			}
			exists = err == nil
		}
		if !exists {
			fallback.Skipped = append(fallback.Skipped, link)
			continue
		}
		if err := copyPath(root, source, link.Path, &budget); err != nil {
			return Fallback{}, fmt.Errorf("copying the target of symbolic link %q: %w", link.Path, err)
		}
		fallback.Copied = append(fallback.Copied, link)
	}
	byPath := func(left, right Entry) int { return strings.Compare(left.Path, right.Path) }
	slices.SortFunc(fallback.Copied, byPath)
	slices.SortFunc(fallback.Skipped, byPath)
	return fallback, nil
}

// copyPath copies the file or directory at source to destination, neither of
// which may contain the other.
func copyPath(root *os.Root, source, destination string, budget *Budget) error {
	return fs.WalkDir(root.FS(), source, func(current string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := budget.spendEntry(); err != nil {
			return err
		}
		copied := filepath.FromSlash(destination + strings.TrimPrefix(current, source))
		if entry.IsDir() {
			return root.Mkdir(copied, 0o755)
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("%q is not a regular file", current)
		}
		return copyFile(root, filepath.FromSlash(current), copied, budget)
	})
}

func copyFile(root *os.Root, source, destination string, budget *Budget) error {
	reader, err := root.Open(source)
	if err != nil {
		return err
	}
	defer func() { _ = reader.Close() }()
	info, err := reader.Stat()
	if err != nil {
		return err
	}
	if info.Size() > budget.Bytes {
		return ErrTooManyBytes
	}
	writer, err := root.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, info.Mode().Perm()|0o200)
	if err != nil {
		return err
	}
	written, copyErr := io.Copy(writer, reader)
	closeErr := writer.Close()
	budget.Bytes -= written
	return errors.Join(copyErr, closeErr)
}

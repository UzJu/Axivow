package integration

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/adapter/claudecode"
	"github.com/UzJu/Axivow/agent/internal/adapter/workbuddy"
)

// managedOwner is a uid/gid pair recorded before an install.
type managedOwner struct {
	uid int
	gid int
}

// InstallOwnership restores ownership of Axivow-managed install paths to the
// home owner. A machine service running as root writes product settings into a
// user's home; without this the files stay root-owned and the user's helper can
// no longer read or rewrite them.
//
// Only the explicitly managed paths and the direct children of managed
// directories are touched. Explicit Axivow-exclusive trees (CaptureTree) are
// walked recursively; a shared product directory or the home tree itself is
// never walked. Paths that existed before the install keep their original
// owner (a root rewrite of a user-owned file is reverted), while newly created
// paths get the home owner.
type InstallOwnership struct {
	home      string
	captured  map[string]managedOwner
	treeRoots map[string]bool
	chown     func(path string, uid, gid int) error
	statOwner func(path string) (managedOwner, bool)
	enabled   bool
}

// NewInstallOwnership returns a fixer for one home. It is active only when the
// process has the platform privileges needed to chown; tests inject their own
// chown/stat functions and force enablement.
func NewInstallOwnership(home string) *InstallOwnership {
	return &InstallOwnership{
		home:      home,
		captured:  map[string]managedOwner{},
		treeRoots: map[string]bool{},
		chown:     chownFilePath,
		statOwner: statPathOwner,
		enabled:   ownershipSupported(),
	}
}

func (o *InstallOwnership) homeOwner() (managedOwner, bool) {
	if o == nil || o.home == "" {
		return managedOwner{}, false
	}
	return o.statOwner(o.home)
}

// managedPath reports whether path is inside this home. Paths outside the home
// (for example a qoder config_dir override) are never chowned. A path that is
// itself a symlink is rejected, and the nearest existing ancestor is resolved
// so a symlinked parent cannot redirect a chown outside the home.
func (o *InstallOwnership) managedPath(path string) bool {
	if o == nil || o.home == "" {
		return false
	}
	path = strings.TrimSpace(path)
	if path == "" {
		return false
	}
	clean := filepath.Clean(path)
	home := filepath.Clean(o.home)
	if clean == home {
		return false
	}
	if !strings.HasPrefix(clean, home+string(filepath.Separator)) {
		return false
	}
	if info, err := os.Lstat(clean); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return false
	}
	return resolvesWithin(clean, home)
}

// resolvesWithin resolves the nearest existing ancestor of path and checks it
// still lies inside home. A non-existent tail cannot introduce symlinks, so
// resolving the first existing ancestor is sufficient.
func resolvesWithin(path, home string) bool {
	resolvedHome, err := filepath.EvalSymlinks(home)
	if err != nil {
		resolvedHome = filepath.Clean(home)
	}
	resolvedHome = filepath.Clean(resolvedHome)
	current := filepath.Clean(path)
	for {
		resolved, err := filepath.EvalSymlinks(current)
		if err == nil {
			resolved = filepath.Clean(resolved)
			return resolved == resolvedHome ||
				strings.HasPrefix(resolved, resolvedHome+string(filepath.Separator))
		}
		parent := filepath.Dir(current)
		if parent == current {
			return false
		}
		current = parent
	}
}

// CaptureTree records ownership recursively for Axivow-exclusive trees. Only
// pass a directory that Axivow owns completely (for example the Claude Mods
// plugin directory); never a shared product directory or a user home.
func (o *InstallOwnership) CaptureTree(roots ...string) {
	if o == nil {
		return
	}
	for _, root := range roots {
		if !o.managedPath(root) {
			continue
		}
		root = filepath.Clean(root)
		if o.treeRoots == nil {
			o.treeRoots = map[string]bool{}
		}
		o.treeRoots[root] = true
		o.captureTree(root)
	}
}

func (o *InstallOwnership) captureTree(path string) {
	if !o.managedPath(path) {
		return
	}
	o.captureOne(path)
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return
	}
	for _, child := range directChildren(path) {
		o.captureTree(child)
	}
}

func (o *InstallOwnership) isTreePath(path string) bool {
	path = filepath.Clean(path)
	for root := range o.treeRoots {
		if path == root || strings.HasPrefix(path, root+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// Capture records the current owner of every managed path and of the direct
// children of managed directories. Call it before Install.
func (o *InstallOwnership) Capture(paths ...string) {
	if o == nil {
		return
	}
	for _, path := range paths {
		o.captureOne(path)
		info, err := os.Lstat(path)
		if err == nil && info.Mode()&os.ModeSymlink == 0 && info.IsDir() {
			for _, child := range directChildren(path) {
				o.captureOne(child)
			}
		}
	}
}

func (o *InstallOwnership) captureOne(path string) {
	if !o.managedPath(path) {
		return
	}
	path = filepath.Clean(path)
	if _, exists := o.captured[path]; exists {
		return
	}
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&os.ModeSymlink != 0 {
		return
	}
	if owner, ok := o.statOwner(path); ok {
		o.captured[path] = owner
	}
}

// Restore chowns managed paths after Install. It returns every failure so the
// caller can warn and count it in the install report without aborting other
// products.
func (o *InstallOwnership) Restore(paths ...string) []error {
	if o == nil || !o.enabled {
		return nil
	}
	home, ok := o.homeOwner()
	if !ok {
		return []error{fmt.Errorf("无法确定 home %s 的所有者", o.home)}
	}
	var errs []error
	restored := map[string]bool{}
	seen := map[string]bool{}
	restore := func(path string) {
		path = filepath.Clean(path)
		if restored[path] {
			return
		}
		if o.isTreePath(path) {
			o.restoreTree(path, home, restored, &errs)
			return
		}
		restored[path] = true
		errs = append(errs, o.restoreOne(path, home)...)
		o.restoreBackups(path, home, restored, &errs)
	}
	for _, path := range paths {
		path = strings.TrimSpace(path)
		if path == "" {
			continue
		}
		path = filepath.Clean(path)
		if seen[path] {
			continue
		}
		seen[path] = true
		restore(path)
		info, err := os.Lstat(path)
		if err == nil && info.Mode()&os.ModeSymlink == 0 && info.IsDir() {
			for _, child := range directChildren(path) {
				restore(child)
			}
		}
	}
	return errs
}

// restoreTree chowns an Axivow-exclusive tree recursively. The caller must have
// registered root with CaptureTree; only paths under root are touched.
func (o *InstallOwnership) restoreTree(path string, home managedOwner, restored map[string]bool, errs *[]error) {
	if !o.managedPath(path) {
		return
	}
	path = filepath.Clean(path)
	if restored[path] {
		return
	}
	restored[path] = true
	*errs = append(*errs, o.restoreOne(path, home)...)
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return
	}
	for _, child := range directChildren(path) {
		o.restoreTree(child, home, restored, errs)
	}
}

func (o *InstallOwnership) restoreOne(path string, home managedOwner) []error {
	if !o.managedPath(path) {
		return nil
	}
	owner, ok := o.captured[filepath.Clean(path)]
	if !ok {
		owner = home
	} else if owner.uid == 0 && home.uid != 0 {
		// 历史 bug 已把这些文件写成 root；本次安装前捕获到的 root 属主不是
		// 用户意图，恢复为 home 属主才能修复既有坏状态。原本属于用户的文件
		// 仍恢复原 uid/gid。
		owner = home
	}
	return o.chownOne(path, owner)
}

// restoreBackups chowns Axivow-created backups beside a managed file. The
// installer names them <path>.axivow.<timestamp>.bak; no other file is touched.
func (o *InstallOwnership) restoreBackups(path string, home managedOwner, restored map[string]bool, errs *[]error) {
	if !o.managedPath(path) {
		return
	}
	matches, err := filepath.Glob(path + ".axivow.*.bak")
	if err != nil {
		*errs = append(*errs, fmt.Errorf("匹配 %s 的备份: %w", path, err))
		return
	}
	for _, match := range matches {
		match = filepath.Clean(match)
		if restored[match] || !o.managedPath(match) {
			continue
		}
		restored[match] = true
		info, statErr := os.Lstat(match)
		if statErr != nil {
			if !os.IsNotExist(statErr) {
				*errs = append(*errs, fmt.Errorf("检查备份 %s: %w", match, statErr))
			}
			continue
		}
		if info.Mode()&os.ModeSymlink != 0 {
			continue
		}
		*errs = append(*errs, o.chownOne(match, home)...)
	}
}

// chownOne is the only place that calls the OS chown. It refuses symlinks so a
// planted link cannot redirect the operation to another target.
func (o *InstallOwnership) chownOne(path string, owner managedOwner) []error {
	info, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return []error{fmt.Errorf("检查 %s: %w", path, err)}
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil
	}
	if err := o.chown(path, owner.uid, owner.gid); err != nil {
		return []error{fmt.Errorf("恢复 %s 属主为 %d:%d: %w", path, owner.uid, owner.gid, err)}
	}
	return nil
}

func directChildren(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	children := make([]string, 0, len(entries))
	for _, entry := range entries {
		children = append(children, filepath.Join(dir, entry.Name()))
	}
	return children
}

// ManagedInstallPaths lists the paths an adapter may create or modify for one
// home. Callers capture these before Install and pass the refreshed list to
// Restore afterwards. Only product settings, Axivow state and their immediate
// parent directories are included; the home itself is excluded.
func ManagedInstallPaths(agentAdapter Adapter, opts InstallOptions, paths InstallPaths) []string {
	var out []string
	seen := map[string]bool{}
	excluded := map[string]bool{}
	product := agentAdapter.Descriptor().ID
	if product == adapter.ProductID("claude-code") {
		// ~/.claude and ~/.claude/skills are shared product/user locations;
		// only the exclusive Axivow Mods tree below them may be touched.
		claudeDir := filepath.Join(opts.Home, ".claude")
		excluded[filepath.Clean(claudeDir)] = true
		excluded[filepath.Clean(filepath.Join(claudeDir, "skills"))] = true
	}
	add := func(path string) {
		path = strings.TrimSpace(path)
		if path == "" {
			return
		}
		path = filepath.Clean(path)
		if path == filepath.Clean(opts.Home) || excluded[path] || seen[path] {
			return
		}
		seen[path] = true
		out = append(out, path)
	}
	addFile := func(path string) {
		path = strings.TrimSpace(path)
		if path == "" {
			return
		}
		add(path)
		// A directory candidate is itself the managed container (for example
		// Cline's hooks directory); its parent may hold unrelated user data.
		if info, err := os.Stat(path); err == nil && info.IsDir() {
			return
		}
		if dir := filepath.Dir(path); dir != filepath.Clean(opts.Home) {
			add(dir)
		}
	}

	addFile(paths.SettingsPath)
	addFile(paths.ProductStatePath)
	if reporter, ok := agentAdapter.(InstallOutcomeReporter); ok {
		for _, path := range reporter.LastInstallOutcome().Paths {
			addFile(path)
		}
	}
	switch product {
	case adapter.ProductID("workbuddy"):
		// Both .workbuddy and .workbuddy-ai roots can exist on one machine.
		for _, path := range workbuddy.ExistingSettingsPaths(opts.Home) {
			addFile(path)
		}
	case adapter.ProductID("claude-code"):
		if opts.ProductStatePath != "" {
			addFile(claudecode.ModsStatusPath(opts.ProductStatePath))
		}
		// ~/.claude/skills/axivow-mods is an Axivow-exclusive tree. The caller
		// also registers it with CaptureTree so Restore walks it recursively.
		addFile(claudecode.ModsPluginDir(filepath.Join(opts.Home, ".claude")))
	}
	return out
}

// RecursiveOwnershipPaths returns Axivow-exclusive trees that must be chowned
// recursively. Callers pass these to InstallOwnership.CaptureTree before
// Install and then call Restore with the refreshed ManagedInstallPaths list.
func RecursiveOwnershipPaths(agentAdapter Adapter, opts InstallOptions) []string {
	if agentAdapter.Descriptor().ID != adapter.ProductID("claude-code") {
		return nil
	}
	return []string{claudecode.ModsPluginDir(filepath.Join(opts.Home, ".claude"))}
}

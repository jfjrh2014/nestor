package cmd

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/jfjrh2014/nestor/internal/config"
	"github.com/jfjrh2014/nestor/internal/dotfiles"
	"github.com/jfjrh2014/nestor/internal/fsutil"
	"github.com/spf13/cobra"
)

func init() {
	editCmd := &cobra.Command{
		Use:   "edit <template-src>",
		Short: "Edit a dotfile template and preview the rendered output",
		Long: `Open a dotfile template in $EDITOR, then show a preview of the rendered output.

If the file doesn't exist yet, a new empty template is created in the configured
dotfiles source directory.

Examples:
  nestor edit gitconfig.tmpl
  nestor edit tmux.conf.tmpl`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runEdit(args[0], cmd.OutOrStdout())
		},
	}
	rootCmd.AddCommand(editCmd)
}

func runEdit(name string, w io.Writer) error {
	cfg, err := config.Load(configPath())
	if err != nil {
		return fmt.Errorf("edit: %w", err)
	}

	srcDir := cfg.Dotfiles.Source
	if srcDir == "" {
		srcDir = config.DefaultDotfilesSource()
	}

	srcPath, err := editTemplatePath(srcDir, name)
	if err != nil {
		return fmt.Errorf("edit: %w", err)
	}
	if isLiveConfigPath(srcPath, "") {
		return fmt.Errorf("edit: template path %q is the live config file; refusing to edit it", srcPath)
	}
	editor, parts, err := parseEditorCommand()
	if err != nil {
		return err
	}
	if _, err := exec.LookPath(parts[0]); err != nil {
		return fmt.Errorf("editor (%s): %w", editor, err)
	}
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		return fmt.Errorf("create source dir: %w", err)
	}
	if err := rejectEditPathSymlinks(srcDir, srcPath); err != nil {
		return fmt.Errorf("edit: %w", err)
	}

	// Create an empty file if it doesn't exist so the editor has something to open.
	isNew := false
	info, err := os.Lstat(srcPath)
	switch {
	case os.IsNotExist(err):
		if err := fsutil.WriteFileSync(srcPath, []byte{}, 0o644); err != nil {
			return fmt.Errorf("create template: %w", err)
		}
		isNew = true
	case err != nil:
		return fmt.Errorf("inspect template: %w", err)
	case !info.Mode().IsRegular():
		return fmt.Errorf("edit: template %q is not a regular file", srcPath)
	}

	if err := runEditor(editor, parts, srcPath); err != nil {
		return err
	}

	// The editor can replace its target while it runs. Re-check the path before
	// previewing so an editor-created symlink cannot make Render read outside
	// the configured source directory.
	if err := rejectEditPathSymlinks(srcDir, srcPath); err != nil {
		return fmt.Errorf("edit: %w", err)
	}
	// The editor can replace a regular file with a hard link to the live config.
	// Re-check file identity before previewing, as with the symlink guard above.
	if isLiveConfigPath(srcPath, "") {
		return fmt.Errorf("edit: editor replaced template with the live config file %q; refusing to preview it", srcPath)
	}
	info, err = os.Lstat(srcPath)
	if err != nil {
		return fmt.Errorf("inspect edited template: %w", err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("edit: template %q is not a regular file", srcPath)
	}

	if isNew {
		fmt.Fprintf(w, "nestor: created %s\n", srcPath)
		fmt.Fprintln(w, "       add it to dotfiles.templates in nestor.yml to deploy it")
	}

	// Preview rendered output (only for .tmpl files).
	if filepath.Ext(srcPath) == ".tmpl" {
		fmt.Fprintln(w, "\n--- preview (rendered) ---")
		data, err := dotfiles.Render(srcPath)
		if err != nil {
			fmt.Fprintf(w, "nestor: render error: %v\n", err)
			fmt.Fprintln(w, "(template saved, but preview failed; fix the reported issue and re-run)")
			return nil
		}
		fmt.Fprintln(w, string(data))
		fmt.Fprintln(w, "--- end preview ---")
	}

	return nil
}

// editTemplatePath keeps an editor target relative to the configured source
// directory. Without this check, ../ names let `nestor edit` create or modify
// arbitrary files even though the command promises to edit a source template.
func editTemplatePath(source, name string) (string, error) {
	if name == "" || filepath.IsAbs(name) {
		return "", fmt.Errorf("template path %q must be relative to dotfiles.source", name)
	}
	root, err := filepath.Abs(source)
	if err != nil {
		return "", fmt.Errorf("resolve source directory: %w", err)
	}
	path := filepath.Join(root, name)
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return "", fmt.Errorf("compare template path with source directory: %w", err)
	}
	if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("template path %q must stay within dotfiles.source", name)
	}
	return path, nil
}

// rejectEditPathSymlinks prevents a relative name from escaping the configured
// source through an existing symlink component. The source directory itself is
// an explicit configured root, so a symlink at that root is allowed.
func rejectEditPathSymlinks(source, path string) error {
	root, err := filepath.Abs(source)
	if err != nil {
		return fmt.Errorf("resolve source directory: %w", err)
	}
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return fmt.Errorf("compare template path with source directory: %w", err)
	}
	current := root
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		if part == "" || part == "." {
			continue
		}
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("inspect %q: %w", current, err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("template path %q traverses symlink %q; refusing to edit through symlinks", path, current)
		}
	}
	return nil
}

func openEditor(path string) error {
	editor, parts, err := parseEditorCommand()
	if err != nil {
		return err
	}
	return runEditor(editor, parts, path)
}

func parseEditorCommand() (string, []string, error) {
	editor := os.Getenv("EDITOR")
	if editor == "" {
		editor = os.Getenv("VISUAL")
	}
	if editor == "" {
		editor = "vi"
	}

	parts, err := splitEditorCommand(editor)
	if err != nil {
		return "", nil, fmt.Errorf("editor command: %w", err)
	}
	if len(parts) == 0 || parts[0] == "" {
		return "", nil, fmt.Errorf("editor command is empty")
	}
	return editor, parts, nil
}

func runEditor(editor string, parts []string, path string) error {
	cmd := exec.Command(parts[0], append(parts[1:], path)...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	if err := cmd.Run(); err != nil {
		return fmt.Errorf("editor (%s): %w", editor, err)
	}
	return nil
}

// splitEditorCommand parses the executable and arguments from EDITOR or
// VISUAL without invoking a shell. Quotes group spaces, and backslashes escape
// the next character outside single quotes.
func splitEditorCommand(command string) ([]string, error) {
	var (
		args    []string
		word    strings.Builder
		quote   rune
		started bool
	)
	flush := func() {
		if started {
			args = append(args, word.String())
			word.Reset()
			started = false
		}
	}

	runes := []rune(command)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if quote == '\'' {
			if r == '\'' {
				quote = 0
			} else {
				word.WriteRune(r)
			}
			started = true
			continue
		}
		if quote == '"' {
			switch r {
			case '"':
				quote = 0
			case '\\':
				if i+1 < len(runes) && (runes[i+1] == '"' || runes[i+1] == '\\') {
					i++
					word.WriteRune(runes[i])
				} else {
					word.WriteRune(r)
				}
			default:
				word.WriteRune(r)
			}
			started = true
			continue
		}

		switch {
		case r == '\'' || r == '"':
			quote = r
			started = true
		case r == '\\':
			if i+1 >= len(runes) {
				return nil, fmt.Errorf("trailing escape")
			}
			i++
			word.WriteRune(runes[i])
			started = true
		case strings.ContainsRune(" \t\r\n", r):
			flush()
		default:
			word.WriteRune(r)
			started = true
		}
	}
	if quote != 0 {
		return nil, fmt.Errorf("unterminated quote")
	}
	flush()
	return args, nil
}

package cli

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/spf13/cobra"

	"leblanc.io/ravigote/internal/config"
	"leblanc.io/ravigote/internal/giturl"
	"leblanc.io/ravigote/internal/gitx"
	"leblanc.io/ravigote/internal/i18n"
	"leblanc.io/ravigote/internal/ui"
)

type addOptions struct {
	scan, name, target, image, test, until string
	tags                                   []string
}

func (a *App) addCommand() *cobra.Command {
	var opts addOptions
	cmd := &cobra.Command{
		Use:                   i18n.T("add.use"),
		Short:                 i18n.T("add.short"),
		Long:                  i18n.T("add.long"),
		DisableFlagsInUseLine: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.add(cmd.Context(), args, opts)
		},
	}
	flags := cmd.Flags()
	flags.StringVar(&opts.scan, "scan", "", i18n.T("add.flag_scan"))
	flags.StringVar(&opts.name, "name", "", i18n.T("add.flag_name"))
	flags.StringVar(&opts.target, "target", "", i18n.T("add.flag_target"))
	flags.StringVar(&opts.image, "image", "", i18n.T("add.flag_image"))
	flags.StringVar(&opts.test, "test", "", i18n.T("add.flag_test"))
	flags.StringArrayVar(&opts.tags, "tag", nil, i18n.T("add.flag_tag"))
	flags.StringVar(&opts.until, "until", config.UntilMR, i18n.T("add.flag_until"))
	flags.Lookup("until").DefValue = "" // the description gives it, in French
	return cmd
}

func (a *App) add(ctx context.Context, args []string, opts addOptions) error {
	if !config.ValidUntil(opts.until) {
		return i18n.E("config.invalid_until", opts.until)
	}
	if opts.scan != "" && len(args) > 0 {
		return i18n.E("add.source_exclusive")
	}
	if opts.name != "" && opts.scan != "" {
		return i18n.E("add.name_single")
	}
	cfg, err := config.Load(a.Paths.Config())
	if err != nil {
		return err
	}
	// With a list that was checked by hand, a project that cannot be added does
	// not discard the others.
	checked := len(args) == 0
	failed := false
	problem := func(name string, err error) error {
		err = i18n.E("add.failed", name, err)
		if !checked || ctx.Err() != nil {
			return err
		}
		failed = true
		a.warn(i18n.T("error.prefix", err))
		return nil
	}
	if checked {
		if opts.scan != "" {
			args, err = a.scan(ctx, cfg, opts.scan)
		} else {
			args, err = a.browse(ctx, cfg)
		}
		if err != nil || len(args) == 0 {
			return err
		}
	}
	if opts.name != "" && len(args) > 1 {
		return i18n.E("add.name_single")
	}

	var projects []config.Project
	for i, found := range a.describeAll(ctx, args, opts) {
		if found.err != nil {
			if err := problem(redactURL(args[i]), found.err); err != nil {
				return err
			}
			continue
		}
		projects = append(projects, found.project)
	}
	if len(projects) == 0 {
		return errReported
	}

	var messages []string
	err = config.Edit(a.Paths, func(e *config.Editor) error {
		for _, project := range projects {
			parsed, err := giturl.Parse(project.URL)
			if err != nil {
				return err
			}
			if existing, ok := findURL(e.Config, parsed); ok {
				if err := problem(project.Name, i18n.E("add.already_present", existing)); err != nil {
					return err
				}
				continue
			}
			if err := e.AddProject(project); err != nil {
				if err := problem(project.Name, err); err != nil {
					return err
				}
				continue
			}
			messages = append(messages, i18n.T("add.done", project.Name, project.Target, project.Until))
			if _, known := e.Config.Forge(parsed.Host); !known {
				forge := e.Config.NewForge(parsed.Host)
				if err := e.AddForge(parsed.Host, forge); err != nil {
					return err
				}
				messages = append(messages, i18n.T("add.forge", parsed.Host, forge.Type, forge.TokenEnv))
			}
			if a.Paths.HasScript(project.Name) {
				messages = append(messages, i18n.T("add.script_found", a.Paths.Script(project.Name)))
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if len(messages) > 0 {
		a.say(strings.Join(messages, "\n"))
	}
	if failed {
		return errReported
	}
	return nil
}

// browse opens the explorer in the current directory.
func (a *App) browse(ctx context.Context, cfg *config.Config) ([]string, error) {
	if !a.UI.Interactive() {
		return nil, i18n.E("add.source_required")
	}
	dir, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	return a.UI.Browse(dir, func(path string) string {
		url, err := originURL(ctx, path)
		if err != nil {
			return i18n.T("add.browse_no_origin")
		}
		parsed, err := giturl.Parse(url)
		if err != nil {
			return i18n.T("add.browse_unsupported")
		}
		if name, known := findURL(cfg, parsed); known {
			return i18n.T("add.browse_known", name)
		}
		return ""
	})
}

type described struct {
	project config.Project
	err     error
}

// describeAll describes the projects a few at a time, because each one may
// need an answer from its remote. The order is kept.
func (a *App) describeAll(ctx context.Context, args []string, opts addOptions) []described {
	if len(args) > 1 {
		a.warn(i18n.T("add.reading", len(args)))
	}
	out := make([]described, len(args))
	slots := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for i, arg := range args {
		wg.Add(1)
		slots <- struct{}{}
		go func() {
			defer wg.Done()
			out[i].project, out[i].err = a.describe(ctx, arg, opts)
			<-slots
		}()
	}
	wg.Wait()
	return out
}

// describe builds the project designated by a path or a URL.
func (a *App) describe(ctx context.Context, arg string, opts addOptions) (config.Project, error) {
	raw := arg
	if info, err := os.Stat(arg); err == nil && info.IsDir() {
		if raw, err = originURL(ctx, arg); err != nil {
			return config.Project{}, err
		}
	} else if !giturl.Looks(arg) {
		return config.Project{}, i18n.E("add.no_such_path")
	}
	parsed, err := giturl.Parse(raw)
	if err != nil {
		return config.Project{}, err
	}
	if parsed.HadSecret {
		a.warn(i18n.T("add.secret_removed", parsed.Clean))
	}
	project := config.Project{
		Name: opts.name, URL: parsed.Clean, Target: opts.target, Image: opts.image,
		Test: opts.test, Tags: opts.tags, Until: opts.until,
	}
	if project.Name == "" {
		project.Name = parsed.Name()
	}
	if !config.ValidName(project.Name) {
		return config.Project{}, i18n.E("config.invalid_name", project.Name)
	}
	if project.Target == "" {
		if project.Target, err = gitx.DefaultBranch(ctx, parsed.Clean); err != nil {
			return config.Project{}, err
		}
	}
	return project, nil
}

// originURL reads the setting itself: "git remote get-url" would apply the
// url.*.insteadOf rewriting.
func originURL(ctx context.Context, dir string) (string, error) {
	git := gitx.Git{Dir: dir}
	if _, err := git.Run(ctx, "rev-parse", "--git-dir"); err != nil {
		return "", i18n.E("add.not_a_repository")
	}
	url, err := git.Line(ctx, "config", "--get", "remote.origin.url")
	if err != nil || url == "" {
		return "", i18n.E("add.no_origin")
	}
	return url, nil
}

func findURL(cfg *config.Config, u giturl.URL) (string, bool) {
	for _, p := range cfg.Projects {
		if other, err := giturl.Parse(p.URL); err == nil && other.Same(u) {
			return p.Name, true
		}
	}
	return "", false
}

// redactURL hides the credentials of a URL given as an argument.
func redactURL(arg string) string {
	if !strings.Contains(arg, "://") {
		return arg
	}
	if parsed, err := giturl.Parse(arg); err == nil {
		return parsed.Clean
	}
	return i18n.T("url.hidden")
}

// scan finds the repositories below dir and lets the user check them.
func (a *App) scan(ctx context.Context, cfg *config.Config, dir string) ([]string, error) {
	if !a.UI.Interactive() {
		return nil, i18n.E("add.scan_interactive")
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return nil, i18n.E("add.not_a_directory", dir)
	}
	var options []ui.Option
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if d != nil && d.IsDir() {
				return fs.SkipDir // unreadable directory
			}
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !d.IsDir() {
			return nil
		}
		if d.Name() == "node_modules" || d.Name() == "vendor" {
			return fs.SkipDir
		}
		if info, err := os.Stat(filepath.Join(path, ".git")); err != nil || !info.IsDir() {
			return nil
		}
		url, err := originURL(ctx, path)
		if err != nil {
			return fs.SkipDir
		}
		parsed, err := giturl.Parse(url)
		if err != nil {
			return fs.SkipDir
		}
		if _, known := findURL(cfg, parsed); !known {
			options = append(options, ui.Option{Label: i18n.T("add.scan_option", path, parsed.Clean), Value: path})
		}
		return fs.SkipDir
	})
	if err != nil {
		return nil, err
	}
	if len(options) == 0 {
		a.say(i18n.T("add.scan_empty", dir))
		return nil, nil
	}
	selected, err := a.UI.MultiSelect(i18n.T("add.scan_title"), options)
	if err == nil && len(selected) == 0 {
		a.say(i18n.T("selection.empty"))
	}
	return selected, err
}

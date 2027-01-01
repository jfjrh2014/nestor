# nestor — Your dev environment, from zero to coding.

**Language:** Go | **License:** MIT | **Author:** Marcus (first name only)

---

## Why nestor?

Nobody owns the full developer environment lifecycle. Dotfile managers don't bootstrap packages. Bootstrap scripts don't manage secrets. Nix is powerful but brutal to learn. chezmoi is close but overwhelms people.

**nestor** does it all: packages, dotfiles, secrets, shell setup, drift detection, rollback. One config file. One command. Beautiful output.

### Competition Matrix

| Feature | nestor | chezmoi | yadm | stow | Ansible |
|---|---|---|---|---|---|
| Package install | ✅ | ❌ | ❌ | ❌ | ✅ |
| Dotfile management | ✅ | ✅ | ✅ | ✅ | ✅ |
| Secret injection | ✅ | ✅ | ❌ | ❌ | Partial |
| Templating | Simple Go | Complex Go | ❌ | ❌ | Jinja2 |
| Drift detection | ✅ | ❌ | ❌ | ❌ | ❌ |
| Rollback | ✅ | Partial | git revert | Manual | ❌ |
| Cross-platform | ✅ | ✅ | ✅ | ✅ | ✅ |
| Easy to learn | ✅ | ❌ | ✅ | ✅ | ❌ |
| Beautiful TUI | ✅ | ❌ | ❌ | ❌ | ❌ |
| Import from others | ✅ | ❌ | ❌ | ❌ | ❌ |
| Profiles/modes | ✅ | Per-host | ❌ | ❌ | Inventory |
| Shell plugin mgmt | ✅ | ❌ | ❌ | ❌ | ❌ |
| Config testing (CI) | ✅ | ❌ | ❌ | ❌ | Partial |

---

## Phase 1: Core (v0.1)

### 1. Single config file — `nestor.yml`

```yaml
version: 1

packages:
  common:
    - git
    - neovim
    - ripgrep
    - fd
    - bat
    - fzf
    - tmux
    - jq
  macos:
    - homebrew/cask: visual-studio-code
    - homebrew/cask: rectangle
  linux:
    - snap: code
  wsl:
    - apt: ubuntu-wsl

dotfiles:
  source: ~/.config/nestor/dotfiles
  strategy: copy    # copy | symlink (default: copy)

  templates:
    - src: gitconfig.tmpl
      dest: ~/.gitconfig
    - src: tmux.conf.tmpl
      dest: ~/.tmux.conf

secrets:
  provider: bitwarden  # 1password | bitwarden | env | vault
  mappings:
    - key: github_token
      inject:
        - ~/.config/gh/hosts.yml: "oauth_token: {{.github_token}}"

shells:
  default: zsh
  plugins:
    - zsh-users/zsh-autosuggestions
    - zsh-users/zsh-syntax-highlighting
    - starship

profiles:
  personal:
    packages: [discord, spotify]
  work:
    packages: [slack, zoom]
```

### 2. `nestor up` — The Magic Command

- Detects OS, arch, package manager
- Installs all packages
- Deploys dotfiles (resolve templates, inject secrets)
- Sets up shell + plugins
- Runs post-install hooks
- Beautiful TUI progress with bubbletea

### 3. `nestor sync` — Capture Current Machine

- Scans current dotfiles
- Detects installed packages
- Generates/updates nestor.yml from live state

### 4. `nestor diff` — Drift Detection

- Compares live state vs config
- Shows missing, extra, changed
- Color-coded minimal output

---

## Phase 2: Polish (v0.2)

### 5. `nestor edit` — Interactive Template Editing

- Opens template in $EDITOR
- Live preview of resolved output
- Validates on save

### 6. `nestor secrets` — Secret Management

- `nestor secrets inject` — resolve all secrets and deploy
- `nestor secrets check` — verify all secrets accessible (dry run)
- Supports: 1Password CLI, Bitwarden CLI, env vars, HashiCorp Vault, plain files
- Secrets NEVER stored in config, only key references

### 7. `nestor list` — What's Managed

- Lists all managed packages, dotfiles, secrets
- Status: installed/missing/drifted

### 8. `nestor add <thing>` — Interactive Add

- `nestor add package ripgrep`
- `nestor add dotfile ~/.bashrc`
- `nestor add secret github_token`
- Interactive prompts, auto-updates config

---

## Phase 3: Power Features (v0.3)

### 9. Profiles/Modes

- `nestor up --profile personal` vs `--profile work`
- Different packages, dotfile variants, secrets
- Swap without reinstalling

### 10. `nestor rollback`

- Snapshot before every `up`
- Roll back if something breaks
- Simple file copies + manifest

### 11. `nestor doctor`

- Health check: packages installed? Dotfiles present? Secrets valid?
- Color-coded report, like `brew doctor` for everything

### 12. TUI Dashboard — `nestor` (no subcommand)

- Beautiful bubbletea TUI
- Shows: managed items, status, last sync time
- Interactive: toggle packages, edit dotfiles, inject secrets
- lazygit-inspired UX

---

## Phase 4: Ecosystem (v0.4+)

### 13. `nestor restore --from <url>`

- Pull someone else's nestor.yml from URL
- Perfect for team onboarding

### 14. Import from existing tools

- `nestor import chezmoi`
- `nestor import yadm`
- `nestor import brewfile`

### 15. `nestor ci` — Test Your Config

- Validates config works from scratch
- Docker container → `nestor up` → verify
- Config-as-code testing

---

## Technical Choices

| Decision | Choice | Why |
|---|---|---|
| Language | Go | Single binary, cross-compile, fast |
| TUI | bubbletea + lipgloss | Best Go TUI framework |
| Config | YAML + Go templates | Universal, readable, no new DSL |
| Secrets | Delegate to existing CLIs | No reinventing crypto |
| Dotfile strategy | Copy by default | Avoids #1 stow complaint |
| Storage | ~/.config/nestor/ + git remote | Standard XDG, version controlled |

## Design Principles

1. Copy by default, symlink optional
2. Simple config, no DSL
3. One command to rule them all
4. Drift detection — nobody else does this
5. Import existing setups — low friction
6. Beautiful output — lipgloss, clean progress

---
2026-10-05: vcs.IsUnborn reported every non-repo directory as unborn (rev-parse fails there too). Gated on IsRepo, +2 tests pinning unborn/born/detached/non-repo. 470 tests, gate green. Next: v0.1 (workflow scope still pending).
2026-10-06: add dotfile no longer fossilizes a typo: refuses a missing source file and materializes the .tmpl into the source dir (skip-if-exists, matching sync capture). +2 tests, 472 total, gate green. Next: v0.1 (workflow scope still pending).
2026-10-07: restore -o and add dotfile no longer mis-handle ~ paths: restore.Write expands ~/... against the real home (the documented example silently created a literal "~" dir in cwd) and refuses ~user/...; add dotfile refuses ~user/... instead of re-rooting it at the wrong home. +3 tests, 475 total, gate green. Next: v0.1 (workflow scope still pending).
2026-10-08: last bare os.WriteFile call sites routed through fsutil.WriteFileSync: nestor init's starter config, edit's new-template starter, and vcs.WriteGitignore (a crash mid-write truncated files config.Load then refused forever). +3 tests, 478 total, gate green. Next: v0.1 (workflow scope still pending).
2026-10-09: restore.Fetch silently truncated configs over 10 MB: io.LimitReader(10MB) fills and returns err=nil on oversized bodies, so the tail was cut off before Validate and the durable write. Now reads one extra byte and refuses with a "too large" error; an exactly-at-limit body still lands whole. +1 test, 479 total, gate green. Next: v0.1 (workflow scope still pending).
2026-10-10: tilde dests with HOME unset are refused at the write boundaries (deploy, diff check, secret inject, snapshot backup, restore) instead of landing under a literal "~" dir relative to cwd; pathutil.ResolveHome centralizes the check. +6 tests, 485 total, gate green. Next: v0.1 (workflow scope still pending).
2026-10-11: remote show/remove without git on PATH reported "no remote configured" (GetRemote swallows the exec error) — remove let the user believe their remote was gone while origin stayed set. All three remote subcommands now gate on HasGit with the shared ErrGitNotFound sentinel. +3 tests, 488 total, gate green. Next: v0.1 (workflow scope still pending).
2026-10-12: the restore side of the tilde boundary missed the 2026-10-10 fix: restoreIn copied straight to the manifest's Original, so "~/.bashrc" landed in a literal "~" dir under the cwd (probed). Restore now resolves dests through pathutil.ResolveHome like createIn. +4 tests, 492 total, gate green. Next: v0.1 (workflow scope still pending).
2026-10-13: renderTemplate's doc promised builtins (env, home) but only env was registered: any template using the documented {{ home }} failed to parse with `function "home" not defined` on every deploy (probed). Registered home; +3 tests pinning render/deploy/check paths. 495 tests, gate green. Next: v0.1 (workflow scope still pending).
2026-10-13b: Deployer.Check reported a symlink dest under COPY strategy as plain drift (its Readlink-target comparison can't match a foreign link), sending users to an 'up' that refuses symlink dests. New CheckForeignLink verdict; diff/doctor/list/dashboard updated (dashboard now shows the blockage instead of a default-silent green row). +4 tests, 499 total, gate green. Next: v0.1 (workflow scope still pending).
2026-10-14: shell.WriteSourceBlock fell through to append on a reversed managed block (end marker before begin: the replace guard never matches, one duplicated block per run — probed), and the durable temp+rename write silently replaced a symlinked rc with a regular file. Reversed shape now refused loudly (same contract as half-removed), writes follow the symlink to the target (link preserved, dangling link refused). +3 tests, 502 total, gate green. Next: v0.1 (workflow scope still pending).
2026-10-15: symlink deploy's fallback branch deleted its own success: after the durable fallbackCopy replaced dest, the leftover os.Remove(dest) (predating the durable writer) destroyed the fresh copy while reporting deployed — probed, every deploy on a no-symlink FS (exFAT/network mounts) would lose the dotfile. Removal dropped; fallback keeps the landed copy. +1 test, 503 total, gate green. Next: v0.1 (workflow scope still pending).
2026-10-16: durable writes (temp+rename) silently replaced a symlinked dest with a regular file while reporting success — bytes landed nowhere the link pointed, target untouched, link destroyed (probed restore.Write and snapshot restore; shell/secrets/dotfiles each had their own policy, restore+snapshot had none). Guard in fsutil.WriteFileSync covers both primitives and every boundary; shell still follows links by resolving targets first. +4 tests, 507 total, gate green. Next: v0.1 (workflow scope still pending).
2026-10-17: restore.Preview hid the profile layer: 'restore --from <team config>' previewed profile names only — profile packages, dotfiles and secret mappings never shown before the user committed the config (family member of the #59-#65 profile sweep). Preview now renders each profile's layered sections in 'up --profile' order, sorted profile names for deterministic output. +3 tests, 510 total, gate green. Next: v0.1 (workflow scope still pending).
2026-10-18: add secret fossilized inject targets the injector refuses forever (~user/... paths, any tilde path when the home lookup fails) — the add "succeeded" and every later 'nestor up' died on the mapping. The prompt now applies the same pathutil.ResolveHome rule as the injector and aborts loudly. +4 tests, 514 total, gate green. Next: v0.1 (workflow scope still pending).
2026-10-19: secret inject targets that corrupt on every 'up' were accepted: a dest of nestor.yml itself (any form — XDG, --config path, tilde) let injectOne append a rendered "key: value" line to the YAML and brick the next Load, and a dest of a managed dotfile got overwritten silently by the next deploy (templates render with no secret data). Refused at validate (base + profiles), at 'add secret' prompting (XDG + live --config path), and in the engine (config-path seam). +10 tests, 524 total, gate green. Next: v0.1 (workflow scope still pending).
2026-10-20: the dotfile side of the inject-collision family was open: a template whose dest is a declared inject target deploys over the injected value on every run without a successful inject (provider down, restore, snapshot), and a template dest of nestor.yml itself rewrites the config that drives it — both accepted (probed). Refused in validate() (base + profile templates vs inject targets across layers), and both 'nestor add' prompts (dotfile dest, secret inject target) apply the same rule so nothing fossilizes. +7 tests, 531 total, gate green. Next: v0.1 (workflow scope still pending).
2026-10-21: snapshot manifests under-reported captures: createIn dropped a missing dest with a bare continue, so a restore of that snapshot restored fewer files than the deploy declares with nothing recording the dest legitimately had no backup. Missing dests are now recorded (FileRef with empty Backup); restore skips recorded skips instead of fabricating content, and non-NotExist stat failures abort the capture instead of counting as missing. +2 tests, 533 total, gate green. Next: v0.1 (workflow scope still pending).
2026-10-22: the engine side of the template-vs-inject collision family was open: a hand-edited config (or one written by an older nestor that never validated) reached dotfiles.Deploy unrefused, so a template over a declared inject target destroyed the injected value on every run and one over nestor.yml rewrote the config driving the deploy — validate() refuses both, but nothing between validate and the write did. up.go now passes Deployer.ProtectedDests (absolute inject targets + live config path) and Deploy refuses those dests loudly, byte-for-byte intact; status commands only Check(), so their deployers stay guard-free. +4 tests, 537 total, gate green. Next: v0.1 (workflow scope still pending).
2026-10-23: the engine self-inject guard only knew the XDG config: `nestor up -c /work/my.yml` with a mapping whose inject target is that same file sailed through validate (IsSelfInject compares XDG only) and the guard (dest == configPathFn() compared raw strings), and every run appended a rendered line to the config driving it. Guard now refuses when the resolved dest (or the raw dest) equals the resolved live config path, wherever --config points. +3 tests, 540 total, gate green. Next: v0.1 (workflow scope still pending).
2026-10-24: WriteSourceBlock ignored its ReadFile error: any rc it couldn't read fell into the append branch with empty content and was regenerated block-only — a mode-000 rc silently loses every user line on the next 'nestor up' (probed; ENOTDIR/dir-at-rc-path only failed later at the rename with cryptic "file exists"). Read errors other than NotExist now refuse with the rc untouched; missing rc stays the first-run append shape. +3 tests, 543 total, gate green. Next: v0.1 (workflow scope still pending).
2026-10-25: injectOne ignored its ReadFile error: a dest that exists but can't be read (mode-000 file, directory at the path) fell into the append branch — the whole-file rewrite replaced every user line with one injected line (probed), or died far away at the rename with a cryptic "file exists" (EISDIR). Read errors other than NotExist refuse up front; missing dest keeps the first-run append shape. Mirrors the 2026-10-24 WriteSourceBlock fix. +2 tests (old dir-dest test deliberately flipped to the new contract), 545 total, gate green. Next: v0.1 (workflow scope still pending).
2026-10-26: the engine self-inject guard's config-path seam was never wired in production: SetConfigPathFn did not exist and only the secrets package's own tests overrode configPathFn, so 'nestor up -c /work/my.yml' with a mapping injecting into that same file appended a rendered secret line to the config driving the run (probed end-to-end with the pre-fix binary: first run rewrote it, later runs re-appended). Exported SetConfigPathFn (nil restores the XDG default) and wired it in root PersistentPreRun. Regression test runs through cobra Execute with cwd in the config dir; its first cut passed vacuously (relative dest resolved outside the config dir — caught by the stray my.yml it left in cmd/). +2 tests, 547 total, gate green. Next: v0.1 (workflow scope still pending).
2026-10-27: import wrote the merge unvalidated: a chezmoi dir managing nestor's own config (dot_config/nestor/nestor.yml — how a chezmoi migrant carries their nestor.yml) imported a template whose dest is ~/.config/nestor/nestor.yml, runImport returned nil and the dest landed in nestor.yml — the next config load refuses the file and every command bricks (probed). The merge is now validated through cfg.Validate() before writeConfig; refusal leaves the config byte-for-byte intact. +2 tests, 549 total, gate green. Next: v0.1 (workflow scope still pending).
2026-10-28: duplicate-dest detection compared raw dest strings: "add dotfile" accepted the absolute spelling of an already-declared "~" dest (probed: two templates for one file, last-wins), and sync's merge dedup would have merged both spellings. New pathutil.SamePath; dup maps in validate (base + profiles), the three add-dotfile compares, and sync's baseDests/mergeDotfiles now key on the expanded shape. +5 tests, 554 total, gate green. Next: v0.1 (workflow scope still pending).
2026-10-30: sync merged scanned dotfiles unvalidated: a mapping injecting into ~/.bashrc plus a .bashrc on disk captured a template onto the inject target (skip maps only know template dests) and wrote a config validate() refuses — probed with the pre-fix binary, every config-loading command then rejected nestor's own sync output until hand-editing. Scanned dotfiles on inject targets (base or profile) or the live config are now skipped with a warning, and the merged config is validated before write (belt mirrors import's 2026-10-27 fix). +2 tests, 556 total, gate green. Next: v0.1 (workflow scope still pending).
2026-10-31: nestor pull adopted whatever the remote carried, validated or not: a pushed config with a self-inject mapping (or any other validate() refusal) pulled "successfully" and every later command bricked on config load — the corruption family's sync-side gap (import 10-27, sync 10-30, now pull). Pull loads the live config after the merge and refuses loudly with an ORIG_HEAD hint; the merge stays committed so the state is inspectable. E2E tests via local bare hub + machine-B clone (fixture lesson: unrelated roots add/add-conflict any shared file, so the remote must descend from local history; clone must name -b main since the bare hub's HEAD dangles). +2 tests (refusal + clean fast-forward), cross-machine sync test payload updated to a config the gate accepts. 558 total, gate green. Next: v0.1 (workflow scope still pending).
2026-11-01: every dest identity check keyed on the ExpandHome string, so "./"- and ".."-spelled dupes were different files: validate() accepted two templates for one dest (probed), the deploy guard deployed a template over a protected dest spelled with a redundant segment (probed: injected value destroyed), and the importer dedup keyed raw strings. New pathutil.CanonicalDest (expand + clean + abs, identity only — writes still resolve through ResolveHome) backs SamePath, IsSelfInject, IsManagedDotfileDest, the validate dup keys (base + profiles), sync's merge dedup, the deploy/inject/add guards, and the importer dedup. +7 tests, 565 total, gate green. Next: v0.1 (workflow scope still pending).
2026-11-02: injectOne's append branch glued the injected line onto a dest whose last line lacked the trailing newline (probed: "export FOO=barexport GITHUB_TOKEN=..." on first injection), and the anchor then matched the glued line so every later rotation appended another glued line instead of replacing in place. The append now terminates the last line first — same contract as WriteSourceBlock. +1 test (append shape + rotation idempotence), 566 total, gate green. Next: v0.1 (workflow scope still pending).
2026-11-03: add dotfile resolved tilde dests with filepath.Join(home, name[1:]) even when the home lookup failed — Join("", "/.bashrc") glued the dest to the filesystem root, and the add captured /.bashrc's content into the source dir when that file existed (probed with the pre-fix binary: exit 0, dest: ~/.bashrc recorded). The comment claimed the dest "stays literal", but Join never produces the literal form. Tilde dests now resolve through pathutil.ResolveHome (the 2026-10-10 contract): ~user/... refused up front (old test flipped deliberately), unavailable home refuses any tilde dest via the addDotfileHome seam. +2 tests, 568 total, gate green. Next: v0.1 (workflow scope still pending).
2026-11-04: the add-dotfile guards discarded the seam's home for a raw ignored lookup, and with HOME unavailable a tilde-declared inject target canonicalized against the cwd — an absolute-spelled add of the very file the config injects into compared unequal and the add succeeded (probed: exit 0, mapping fossilized, every later deploy overwrites the injected value). The seam's home now flows through to every comparison, and a tilde target it cannot resolve refuses the comparison loudly (shared collidesWithInjectTarget helper, wired into both the add-dotfile and add-secret prompts). +3 tests, 571 total, gate green. Next: v0.1 (workflow scope still pending).
2026-11-05: import tolerated an unresolvable home where every other boundary refuses: Yadm.Import's ignored lookup TrimPrefix("" )+"/" off every absolute path (managed files became ~/home/u/..., /tmp/outside.txt merged as an in-home dest ~/tmp/outside.txt — probed), and MergeResult silently degraded its canonical dedup (tilde import beside the absolute-spelled entry merged as two files, last-wins deploy). Both refuse loudly now; config byte-for-byte intact on refusal. +2 tests, 573 total, gate green. Next: v0.1 (workflow scope still pending).
2026-11-06: the profile-override warner and the snapshot list keyed raw dest strings: a profile template over a base dest spelled with the other tilde/absolute form is the same file (validate deliberately allows base-vs-profile dups), but the raw compare missed it — the override deployed with no warning (the warner's own "never silent" contract) and the dest was snapshot-backed-up twice. Both key pathutil.CanonicalDest now; the deploy guard's home lookup is hoisted and shared. +2 tests, 575 total, gate green. Next: v0.1 (workflow scope still pending).
2026-11-08: sync's profile capture keyed its base-dest skip map on ExpandHome, so a scan result spelling a base dest with a redundant segment (/home/u/./.bashrc over base ~/.bashrc) compared unequal — the same file was skipped once as base-managed AND merged into the profile as a second template for the dest (probed: double-deployed under --profile, scan shape mutated). The map keys on pathutil.CanonicalDest like every other dest identity map. First fixture used "./.bashrc", which resolves against the cwd rather than home and failed identically with and without the fix — re-derived from the fixture before trusting the red. +2 tests, 577 total, gate green. Next: v0.1 (workflow scope still pending).
2026-11-09: 'nestor ci' keyed its template dest maps on raw strings: a profile template spelled absolute over a base ~/.bashrc (same file) passed with "config valid" and no override warning (probed with the HEAD binary), while the same-spelling case warned. templateFindings and validateProfiles' base-dest map now key on pathutil.CanonicalDest (home via a homeFn seam), the rule up.go's warner adopted 2026-11-06. +2 tests (mixed/redundant-segment spellings warn; distinct dest stays silent), 579 total, gate green. Next: v0.1 (workflow scope still pending).
2026-11-10: nestor push published configs nestor itself refuses to load: a self-inject mapping (any validate() refusal) committed and pushed with exit 0 (probed with the HEAD binary; 'list' on the same machine then refused it), so every other machine's pull (which refuses since 2026-10-31) inherited the brick. Push now loads the live config before init/remote/commit and refuses loudly, repo and config untouched; a missing config keeps the old path. Heal test's fixture lacked version: 1 and was updated deliberately. +2 tests (refusal + valid push still publishes), 581 total, gate green. Next: v0.1 (workflow scope still pending).
2026-11-11: 'add secret' with the inject prompt skipped (blank line or closed stdin) wrote a mapping with an empty inject map and exited 0 — validate() rejects that shape, so every later command, including the list/edit a user would reach for, failed to load nestor.yml (probed with the HEAD binary). Skipping now refuses with the config byte-for-byte unchanged (base + profile branches), and writeConfig validates before every add write (the belt import and sync already carry). The old skip test pinned the bricking shape and was flipped deliberately. +1 net test (582 total), gate green. Next: v0.1 (workflow scope still pending).
2026-11-12: add dotfile named templates <base>.tmpl, so two files sharing a basename (~/.config/git/config, ~/.ssh/config) collided: the second add "kept existing template" config.tmpl and recorded its dest against the first file's template — the next 'nestor up' deployed git's config over ~/.ssh/config (probed with the HEAD binary: both adds and up exit 0, ssh config destroyed). A name that already backs a different file now falls through to the first <base>-N.tmpl that is this dest's own (re-add) or wholly unused (orphans on disk skipped). Importers (chezmoi/yadm) still name srcs by basename — next candidate. +2 tests, 584 total, gate green. Next: v0.1 (workflow scope still pending).
2026-11-13: import named every dotfile src <base>.tmpl, so a chezmoi/yadm tree with ~/.config/git/config and ~/.ssh/config recorded both on config.tmpl (probed with the HEAD binary: exit 0, list showed both managed) — the next 'nestor up' deploys one file's bytes over the other. MergeResult now gives a src already used by another template (base, profiles, or earlier in the same import) the first free <base>-N.tmpl, the rule add dotfile adopted 2026-11-12; already-declared dests still dedup with their src untouched. +2 tests, 586 total, gate green. Next: v0.1 (workflow scope still pending).
2026-11-14: sync named scanned srcs <name>.tmpl, so merging into a config that already backed another file with that name (ZDOTDIR's ~/.config/zsh/.zshrc on .zshrc.tmpl) recorded the scanned ~/.zshrc on the same src; the copy step kept the existing template and diff told the user to run 'up', which deploys the ZDOTDIR file over ~/.zshrc (probed with the HEAD binary). New uniqueScanSrcs gives merged entries the first unclaimed, non-orphan <base>-N.tmpl (same rule as add dotfile 11-12 and import 11-13), and copyDotfileTemplates reads the scanned file from its dest instead of the src name. +2 tests, 588 total, gate green. Next: v0.1 (workflow scope still pending).
2026-11-15: dotfiles.source in the ~user/... form (or any ~ form with HOME unavailable) passed through Load literally, so 'add dotfile' wrote templates into a "~root/dotfiles" dir under the cwd and exited 0 (probed with the HEAD binary) — templates scattered per working directory, invisible to 'up' run elsewhere. validate() refuses ~user sources and Load resolves the source through pathutil.ResolveHome (the 2026-10-10 contract). +2 tests, 590 total, gate green. Next: v0.1 (workflow scope still pending).
2026-11-16: a relative dotfiles.source ("source: dotfiles") resolved against the cwd, so 'add dotfile' run from another directory wrote templates under it and exited 0, and 'diff' run elsewhere reported every src missing (probed with the HEAD binary). Load now anchors a relative source on the config file's directory; absolute, tilde and empty sources keep their meaning. +2 tests, 592 total, gate green. Next: v0.1 (workflow scope still pending).
2026-11-17: config-writing commands persisted the machine-resolved dotfiles.source: Load expands it for callers, Marshal wrote that back, so the first 'add'/'sync' turned "~/dotfiles" into one machine's absolute home (and a config-relative "dotfiles" into this checkout's path) — probed with the HEAD binary; the pushed config then points every other machine at a dir that doesn't exist there. Load remembers the file's spelling and Marshal restores it unless a caller set a new source. +2 tests, 594 total, gate green. Next: v0.1 (workflow scope still pending).
2026-11-18: sync wrote the default dotfiles.source as this machine's absolute home ("/home/<user>/.config/nestor/dotfiles") on a fresh run or a merge into a config with no source — the 11-17 spelling fix only covers sources the file spelled. A second machine with another home pulled a config pointing at a dir that doesn't exist there, and 'up' deployed nothing (probed with the HEAD binary). Marshal now writes an unspelled source equal to the default as ~/.config/nestor/dotfiles; custom sources and a file's own spelling are untouched. +2 tests, 596 total, gate green. Next: v0.1 (workflow scope still pending).
2026-11-19: import recorded dotfile templates and copied nothing: every chezmoi/yadm import exited 0 with an empty source dir, so each imported dotfile was src-missing from the first 'nestor up' and 'diff' pointed at an 'up' that can't fix it (probed with the HEAD binary). Importers now record each dotfile's origin file and import materializes new templates after validate, before the config write; an unreadable origin refuses with nothing written, and an orphan template already on disk gets the next <base>-N.tmpl instead of being adopted. +2 tests, 598 total, gate green. Possible next: chezmoi's own "dot_x.tmpl" templates decode to a ".x.tmpl" dest. v0.1 still needs the workflow scope.
2026-11-20: chezmoi import kept chezmoi's own .tmpl/.literal suffix attributes in the dest: dot_gitconfig.tmpl imported as ~/.gitconfig.tmpl on .gitconfig.tmpl.tmpl, and 'up' deployed ~/.config/git/ignore.tmpl beside the real file (probed with the HEAD binary). decodeChezmoiPath now strips the suffix from the target's final component (".literal" ends parsing, so foo.tmpl.literal manages foo.tmpl). +2 tests, 600 total, gate green. Possible next: chezmoi templates using .chezmoi.* data fail to render on deploy, and 'up' still reports "environment is up" with exit 0 when dotfiles failed. v0.1 still needs the workflow scope.
2026-11-21: 'up' reported "0 deployed, 1 failed" and then ended with a green "environment is up" anyway (probed with the HEAD binary). The run now tallies per-item failures (packages, dotfiles, secrets provider/resolve/targets, shell plugins and rc write) and the result line warns "environment is partly up: 1 dotfile(s) failed (see above)". Exit code stays 0, per the pinned per-target-failure contract (TestUpRefusesSelfInjectViaConfigFlag), same as 'secrets inject'. +2 tests, 602 total, gate green. Open question for Rez: should 'up' exit non-zero when something failed (scripts chaining 'nestor up &&' can't tell today)? Possible next: chezmoi templates using .chezmoi.* data fail to render on deploy. v0.1 still needs the workflow scope.
2026-11-22: import named every dotfile <name>.tmpl, so 'up' rendered plain files as Go templates: a chezmoi .vimrc with "{{{" fold markers failed with `unexpected "{"` and never deployed (probed with the HEAD binary). Only files chezmoi marks as templates (.tmpl, not .literal) stay .tmpl now; plain chezmoi and all yadm files import under their own name and copy byte for byte, a plain name ending in .tmpl gets .literal, and <base>-N collision names keep the kind. Flipped TestChezmoiImport/TestYadmImport (they pinned .bashrc.tmpl) and moved TestImportMaterializesTemplates' orphan to .bashrc. +2 tests, 604 total, gate green. chezmoi's own .chezmoi.* templates still fail loudly on deploy (nestor can't supply that data). Next: 'add dotfile' has the same plain-as-.tmpl bug, and records an absolute dest for a path under HOME. v0.1 still needs the workflow scope.
2026-11-23: 'add dotfile' recorded every file as <name>.tmpl, so a .bashrc alias with docker's --format '{{.Names}}' made 'up' fail with "nil data; no entry for key" and the file never deployed (probed with the HEAD binary). New dotfiles.RendersToItself parses with the deploy renderer: content that renders back to itself keeps <name>.tmpl, anything else is captured plain under its own name (.literal for a name already ending .tmpl, importer's rule; numbered collision names keep the kind). A re-add of a dest already on <base>.tmpl keeps that src. +3 tests, 607 total, gate green. Next: 'sync' capture (scanDotfiles) still names everything .tmpl, same bug. v0.1 still needs the workflow scope.
2026-11-24: 'sync' recorded every captured dotfile as <name>.tmpl, so a .bashrc alias with docker's --format '{{.Names}}' made 'up' fail with "nil data; no entry for key" and .bashrc never deployed (probed with the HEAD binary). scanDotfiles now uses dotfiles.RendersToItself like 'add': content that renders back to itself keeps <name>.tmpl, anything else is captured plain under its own name. uniqueScanSrcs renumbers through importer.NumberedSrc, so a plain capture stays plain (.bashrc-2, not .bashrc-2.tmpl). +2 tests, 609 total, gate green. With import, add and sync fixed, every capture path now keeps plain files plain. Possible next: 'add dotfile' records an absolute dest for a path under HOME. v0.1 still needs the workflow scope.
2026-11-25: 'add dotfile' recorded the dest exactly as typed: a relative ".vimrc" became dest ".vimrc", and 'up' run from another directory deployed it there instead of into HOME; an absolute path under HOME pinned the entry to this machine's home (both probed with the HEAD binary). New portableDest records paths under HOME as ~/<rel> and anything else as a clean absolute path; tilde spellings are kept as typed. +2 tests, 611 total, gate green. Possible next: check 'sync' and import for the same dest shape. v0.1 still needs the workflow scope.
2026-11-26: yadm import added nothing: `yadm list -a` is `git ls-files` run from the work tree, so it prints relative paths (".bashrc"), but the importer treated every line as absolute and skipped all of them as "outside home" (probed with the HEAD binary and real yadm: "skipped: 2", exit 0, config untouched). Relative lines now resolve against `yadm rev-parse --show-toplevel`; an unknown work tree refuses instead of guessing; files outside HOME still skip. Re-probe imported ~/.bashrc and ~/.config/git/config with byte-identical copies. +2 tests, 613 total, gate green. Possible next: the old TestYadmImport fake still feeds absolute paths, which real yadm never prints. v0.1 still needs the workflow scope.
2026-11-27: chezmoi import pulled chezmoi's own files into home: only ".git" was skipped, so .chezmoiignore, .chezmoi.toml.tmpl, .chezmoiversion, .chezmoiscripts/ and .chezmoitemplates/ (plus .editorconfig, .github, nested .hidden files) became dotfiles that 'up' would write into ~ (probed with the HEAD binary: 7 imported where chezmoi manages 2). decodeChezmoiPath now skips any source name starting with a literal "." at any depth, tested on the raw name so private_.secret still maps to ~/.secret (checked against chezmoi v2.74.2). Re-probe: nestor imports exactly what 'chezmoi managed --include files' lists. +2 tests, 615 total, gate green. Possible next: run_ scripts under dot_ dirs (dot_config/run_once_x.sh) still import as files; chezmoi treats them as scripts. v0.1 still needs the workflow scope.
2026-11-28: chezmoi import mis-read chezmoi's special names: anything under an exact_ dir was skipped (exact_ only means "prune unmanaged files", the files are still managed), while run_ scripts, symlink_ links, modify_ scripts and remove_ orders in nested dirs imported under their raw names (~/.config/run_once_setup.sh etc.) for 'up' to deploy as files. Probed with the HEAD binary vs chezmoi v2.74.2 'managed': 2 real files dropped, 4 bogus ones added (plus empty_blank under its raw name). exact_ is now stripped on dirs, empty_ and literal_ are handled as name attributes, and run_/symlink_/modify_/remove_/encrypted_ entries are skipped. Flipped TestChezmoiPathDecode's exact_ row (it pinned the skip). Re-probe imports the 4 plain files chezmoi lists; the modify_ target is skipped on purpose, its contents come from a script. +2 tests, 617 total, gate green. Possible next: the old TestYadmImport fake still feeds absolute paths. v0.1 still needs the workflow scope.
2026-11-29: yadm import managed alternates under their raw names: a repo with .gitconfig##os.Linux and .gitconfig##default imported both as dotfiles (~/.gitconfig##os.Linux etc.) and left ~/.gitconfig itself unmanaged, so 'up' on another machine wrote the "##" files and no .gitconfig (probed with the HEAD binary and yadm 3.5.0). Alternates now import once under the real path (## stripped from every component, directory alternates too), copied from the file 'yadm alt' selected on this machine; an alternate with nothing selected is skipped. +2 tests, 619 total, gate green. Possible next: the old TestYadmImport fake still feeds absolute paths. v0.1 still needs the workflow scope.
2026-11-30: chezmoi import dropped the file modes chezmoi keeps in source names: private_dot_netrc is a 0644 file in the source dir (git keeps no group/world bits), the template copied that mode, and 'up' on a fresh machine created ~/.netrc 0644 with its password world-readable; executable_ scripts deployed without +x (probed with the HEAD binary). The chezmoi importer now records each dest's mode from its private_/executable_/readonly_ attributes (Result.Perms) and import writes the template with it; yadm keeps copying the live file's mode. +2 tests, 621 total, gate green. Not covered: private_ on directories (private_dot_ssh/) still deploys the dir at 0755. v0.1 still needs the workflow scope.
2026-12-04: chezmoi import now preserves private_ directories at 0700 before deployment, tightening existing dirs without touching their contents; +1 regression test covers new/existing private dirs and normal 0755 dirs. 622 total, full gate green. Next: make the old TestYadmImport fake emit work-tree-relative paths like real yadm. v0.1 still needs workflow scope.
2026-12-05: aligned TestYadmImport's fake yadm list with real relative-path output; the test now stubs rev-parse and checks command order, dests, and origin (red-proof fails when relative-path resolution is disabled). 622 tests, full gate green. Next: v0.1 workflow scope remains pending (GitHub token lacks workflow scope).
2026-12-06: with HOME unset, configPath selected /.config/nestor/nestor.yml and sync scanned the cwd as HOME; both now refuse safely, while explicit/local config paths still work. +2 regression tests, 624 total; full gate and isolated e2e green. Next: v0.1 still needs GitHub workflow scope.
2026-12-07: `nestor edit` now refuses ../ and symlink escapes before opening files or creating the source dir; +2 regression tests, 626 total, full gate green. Next: v0.1 still needs GitHub workflow scope.
2026-12-08: Branch now distinguishes detached HEAD from malformed HEAD; alignment refuses broken HEAD without rewriting it. +1 regression test, 627 total, full gate and push e2e green. Next: v0.1 still needs GitHub workflow scope.
2026-12-09: Added ordered post_install shell hooks after up setup; failures are tallied and later hooks still run. +3 tests, 630 total; full gate and both e2e cases green. Next: v0.1 still needs GitHub workflow scope.
2026-12-10: Brewfile import now strips option commas before formula/cask names, so optioned entries import correctly. +1 regression test, 631 total; full gate and optioned/clean CLI probes green. Left untracked .github/ untouched. Next: v0.1 still needs GitHub workflow scope.
2026-12-11: symlink deploy now uses a unique sibling temp link so it cannot delete a user's file at the old deterministic suffix. +1 regression test, 632 total; full gate and failing/clean CLI probes green. Left untracked .github/ untouched. Next: v0.1 still needs GitHub workflow scope.
2026-12-12: add dotfile now refuses when relative-path resolution fails instead of continuing with a cwd-dependent path. +1 regression test, 633 total; full gate and failing/clean CLI probes green. Left untracked .github/ untouched. Next: v0.1 still needs GitHub workflow scope.
2026-12-13: nestor edit now parses quoted EDITOR/VISUAL commands; malformed quoting refuses before launch. +1 regression test, 634 total; full gate and CLI probes green after correcting the e2e newline expectation. No existing fixtures changed; untracked .github/ left untouched. Next: continue editor-flow review; v0.1 still needs workflow scope.
2026-12-14: nestor edit now validates EDITOR/VISUAL syntax before creating the source dir or starter template, so malformed commands leave no orphan. +1 regression test, 635 total; full gate and failing/clean CLI probes green. No existing fixtures changed; untracked .github/ left untouched. Next: continue editor-flow review; v0.1 still needs workflow scope.
2026-12-15: nestor edit now refuses directory and other non-regular template paths before launching the editor; +1 regression test, 636 total, full gate and CLI probes green. Left untracked .github/ untouched. Next: continue editor-flow review; v0.1 still needs GitHub workflow scope.
2026-12-16: edit now labels render failures as preview failures, not always syntax errors; +1 regression test, 637 total, full gate and CLI probes green after correcting the temporary E2E fixture's newline quoting. Updated the existing render-error assertion; left untracked .github/ untouched. Next: continue editor-flow review; v0.1 still needs GitHub workflow scope.
2026-12-17: nestor edit now checks the editor executable before creating the source directory or starter template, preventing an empty orphan when the configured editor is missing; +1 regression test, 638 total. Full gate and failing/clean CLI probes green after correcting the E2E fixture to use Nestor's HOME-based config path. Left untracked .github/ untouched. Next: continue editor-flow review; v0.1 still needs GitHub workflow scope.
2026-12-18: nestor edit now refuses the active config file as a template target, preventing accidental config corruption; +1 regression test, 639 total. Full gate and refusing/clean CLI probes green. Left untracked .github/ untouched. Next: continue editor-flow review; v0.1 still needs GitHub workflow scope.
2026-12-19: editor now refuses hard-link aliases of the live config after path expansion; +1 test, 640 total; full gate and fresh-binary refusal/clean probes green. Corrected test-fixture ordering and an E2E newline escape; left untracked .github/ untouched. Coverage summary mismatched (go test 2.5%, go tool cover 83.3%), so no aggregate claim. Next: continue editor-flow review; v0.1 still needs GitHub workflow scope.
2026-12-20: edit revalidates the target after editor exit; refuses editor-created symlinks before preview. +1 regression test, 641 total; red-proof, full gate, and fresh-binary refusal/clean probes green. Corrected the new fixture's newline escapes before red-proof; no existing fixtures changed; left untracked .github/ untouched. Next: continue editor-flow review; v0.1 still needs GitHub workflow scope.
2026-12-21: edit now re-checks file identity after the editor exits, refusing an editor-created hard link to the live config before preview. +1 regression test, 642 total; full tests, gofmt, vet, staticcheck, cmd race tests, CGO-disabled build, and fresh-binary refusal/clean probes green. Corrected the E2E harness quoting before its successful rerun; left untracked .github/ untouched. Next: continue editor-flow review; v0.1 still needs GitHub workflow scope.
2026-12-22: `nestor secrets check` now reports non-NotExist injection-target stat errors as issues instead of saying "will be created"; +1 regression test, 643 total, full gate and failing/clean CLI probes green. Next: continue secrets dry-run audit; v0.1 still needs GitHub workflow scope.
2026-12-23: `nestor secrets check` now flags destination symlinks that `injectOne` refuses instead of reporting them ready; +1 regression test, 644 total. Full gate and symlink/clean CLI probes passed after correcting the E2E label formatting. Left untracked `.github/` untouched. Next: continue secrets dry-run audit; v0.1 still needs GitHub workflow scope.
2026-12-24: `nestor secrets check` now uses `ResolveHome` and reports tilde targets as issues when HOME is unavailable, matching `inject`; +1 regression test, 645 total. Red-proof, full gate, and failing/clean CLI probes passed after correcting the first probe's target filename. No existing fixtures changed; left untracked `.github/` untouched. Next: continue secrets dry-run audit; v0.1 still needs GitHub workflow scope.
2026-12-25: `nestor secrets check` now flags directory targets that `inject` refuses; +1 regression test, 646 total. Red-proof, full gate, and failing/clean CLI probes passed. Left untracked `.github/` untouched. Next: continue secrets dry-run audit; v0.1 still needs GitHub workflow scope.
2026-12-26: `nestor secrets check` now flags the active non-XDG config as an inject target, matching `inject`; +1 regression test, 647 total. Red-proof, full gate, and fresh-binary refusal/control probes passed after correcting the temporary control fixture newline. Left untracked `.github/` untouched. Next: continue secrets dry-run audit; v0.1 still needs GitHub workflow scope.
2026-12-27: `secrets inject` now refuses existing non-regular targets before reading or writing, preventing FIFO hangs and socket/device replacement; `secrets check` marks them as issues. +2 tests, 649 total (647 baseline); red-proof, full tests, gofmt, vet, staticcheck, cmd/secrets race tests, CGO-disabled build, and fresh-binary special-file refusal/regular control probes passed. Left untracked `.github/` untouched. Next: audit unreadable regular-target parity; v0.1 still needs GitHub workflow scope (current token scopes omit `workflow`).
2026-12-28: `secrets check` now streams existing regular targets to detect read failures and match `inject`; +1 regression test, 650 total (649 baseline). Red-proof, full tests, gofmt, vet, staticcheck, cmd race, CGO-disabled build, and unreadable/readable CLI probes passed. The first control-inject probe had a root-owned temp dir; corrected fixture ownership and reran clean. Left untracked `.github/` untouched. Next: continue the secrets-check parity audit; v0.1 still needs GitHub workflow scope (current token scopes omit `workflow`).
2026-12-29: `secrets check` now reports missing targets under dangling ancestor symlinks as issues while keeping valid directory symlinks and ordinary missing parents working; +1 regression test, 651 total (650 HEAD). Red-proof, full tests, gofmt, vet, staticcheck, cmd race, CGO-disabled build, and fresh-binary refusal/control probes passed. Left untracked `.github/` untouched. Next: continue secrets-check parity; GitHub workflow scope remains missing.
2026-12-30: `secrets inject` now refuses empty resolved values like `secrets check`; +1 regression test, 652 total (651 HEAD). Red-proof confirmed empty results were accepted pre-fix; full tests, gofmt, vet, staticcheck, secrets race, CGO-disabled build, and fresh-binary refusal/no-damage probe passed. Left untracked `.github/` untouched. Next: continue secrets-check parity; GitHub workflow scope remains missing.
2026-12-31: `secrets check` and `inject` now refuse hard-link aliases of the active config; +2 regression tests, 654 total (652 baseline). Red-proof, full tests, gofmt, vet, staticcheck, cmd/secrets race, CGO-disabled build, and fresh-binary refusal/control probes passed after correcting the inject-output assertion. Left untracked `.github/` untouched and refreshed the ignored `nestor` build. Next: continue secrets-check parity; workflow scope remains missing.
2027-01-01: `secrets check` now flags missing targets whose raw path is blocked by `..`, including symlink redirection; +2 tests, 656 total (654 baseline). Red-proof, full tests, gofmt, vet, staticcheck, cmd/secrets race, CGO-disabled build, and fresh-binary refusal/control probes passed. Left pre-existing `.github/` untouched. Next: continue secrets-check parity; GitHub workflow scope remains missing.

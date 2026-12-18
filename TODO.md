- Cache on nginx:
```ini
location ~* ^/storage/assets/res/app\.chunk\..+\.(js|css)$ {
    etag off;                    # optional
    if_modified_since off;         # optional
    add_header Cache-Control "public, max-age=31536000, immutable";
}
```

- Formalize a deploy method in Atlas:
  For now, the app-facing skill (`skills/atlas-app/SKILL.md`, §4) tells the app agent to ask the operator:

  > **Before writing the pipeline, ask how artifacts will be delivered to production.** The delivery mechanism is the programmer/DevOps's decision — never assume one. Ask, for example: "How will the CI/CD send the files to the server — rsync/scp directly from the workflow, a git pull on the server, a webhook that triggers the deploy, or something else?" The rules below apply regardless of the answer.

  In the future, Atlas will formalize its own deploy method with a standard mechanism to pull
  updates, so pipelines no longer need to choose a transport — update the skill accordingly then.

- Domain backend logs in the TUI:
  Add log inspection from Domain Detail (key binding(s)), covering **normal stdout/stderr** and
  failures — not error-only. systemd collects both streams in the journal; expose them in a
  scrollable view (`less -R` or a Bubble Tea log component with search / line wrap).
  Prefer **two entry points** (or tabs) so operators can switch without juggling flags:
  - **Output** — recent service log (`journalctl -u <domain>.service -n 80 --no-pager`, optional
    `-o short-iso`), startup lines, request logs, `fmt.Print` / structured logging, etc.
  - **Errors** — same unit filtered to elevated priority (`-p err` or `-p warning`) for crash
    loops, panics, exit codes, permission denied, bind errors.
  Follow the project with `Follow`/live tail only if it stays simple; default to a snapshot tail.
  Use the same `commandRunner` contract as provisioning (fixed argv, no shell); sandbox mode
  shows a stub or sample lines when the unit does not exist.

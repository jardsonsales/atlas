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

- Cache on nginx:
```ini
location ~* ^/storage/assets/res/app\.chunk\..+\.(js|css)$ {
    etag off;                    # optional
    if_modified_since off;         # optional
    add_header Cache-Control "public, max-age=31536000, immutable";
}
```

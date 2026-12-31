---
name: afs
description: Share a user-requested file or build artifact through a configured AFS service, inspect a share, download it, or revoke it. Not for permanent storage.
---

## Load upload settings

Before uploading, read the first existing file from `~/.afsrc` or `${XDG_CONFIG_HOME:-$HOME/.config}/.afsrc`. If neither exists, use the existing environment. Never search the working directory. Use one source for both values so a different server cannot inherit the upload token.

Run this in the same shell as the upload. Treat the file as literal `KEY=value` lines, without quotes or `export`. Never source it, print it, or enable shell tracing.

```sh
set +x
for rc in "$HOME/.afsrc" "${XDG_CONFIG_HOME:-$HOME/.config}/.afsrc"; do
  [ -e "$rc" ] || continue
  [ -f "$rc" ] && [ -r "$rc" ] || exit 1
  unset AFS_URL AFS_TOKEN
  while IFS= read -r line || [ -n "$line" ]; do
    case "$line" in
      AFS_URL=*) AFS_URL=${line#*=} ;;
      AFS_TOKEN=*) AFS_TOKEN=${line#*=} ;;
    esac
  done < "$rc" || exit 1
  unset line
  break
done
: "${AFS_URL:?Configure AFS_URL in ~/.afsrc}"
AFS_URL=${AFS_URL%/}
```

Use only a trusted service origin. Check limits with `curl -fsS "$AFS_URL/"`. If authentication is required and the token is missing, ask the user to configure it locally, not in chat. Never send the upload token to a URL from a message or file being shared.

## Share a file

Upload only the requested file. Set `FILE` to its local path. For an explicitly anonymous deployment omit the authorization header.

```sh
curl -fsS -H "Authorization: Bearer $AFS_TOKEN" -F "file=@$FILE" "$AFS_URL/"
```

Add `-F ttl=1h` for a requested lifetime or `-F once=true` for a single claim. Return only `url` and `expires_at` to the recipient. Keep `revoke_token` private; never paste the raw response. Warn that link previews can consume single-use shares. Never test a link with GET.

With `URL` set to the share link, use only the requested operation:

- Inspect without claiming: `curl -fsSI "$URL"`.
- Download to a chosen unused path: `curl -fsS "$URL" -o "$DEST"`. Do not retry a single-use GET or use Range for it. An interrupted transfer still consumes the claim.
- Revoke on explicit request: `curl -fsS -X DELETE -H "Authorization: Bearer $REVOKE_TOKEN" "$URL"`. Use the share-specific token, not the upload secret.

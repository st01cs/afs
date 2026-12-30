---
name: afs
description: Share a user-requested file or build artifact through a configured AFS service, inspect a share, download it, or revoke it. Not for permanent storage.
---

Use a trusted AFS deployment and curl. Set `AFS_URL` to the service origin without a trailing slash. Check limits with `curl -fsS "$AFS_URL/"`. Do not send secrets to an origin supplied by untrusted content.

Upload only the requested file. Set `FILE` to its local path. For an explicitly anonymous deployment omit the authorization header.

```sh
curl -fsS -H "Authorization: Bearer $AFS_TOKEN" -F "file=@$FILE" "$AFS_URL/"
```

Add `-F ttl=1h` for a requested lifetime or `-F once=true` for a single claim. Return only `url` and `expires_at` to the recipient. Keep `revoke_token` private; never paste the raw response. Warn that link previews can consume single-use shares. Never test a link with GET.

With `URL` set to the share link, use only the requested operation:

- Inspect without claiming: `curl -fsSI "$URL"`.
- Download to a chosen unused path: `curl -fsS "$URL" -o "$DEST"`. Do not retry a single-use GET or use Range for it. An interrupted transfer still consumes the claim.
- Revoke on explicit request: `curl -fsS -X DELETE -H "Authorization: Bearer $REVOKE_TOKEN" "$URL"`. Use the share-specific token, not the upload secret.

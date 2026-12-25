umask 077

me="google-workspace-mint"
dir="${1:?usage: $me DIR}"

work="$(mktemp -d "$dir/.mint.XXXXXXXX")"
trap 'rm -rf -- "$work"' EXIT

if ! jq -ne '
    env.GOOGLE_WORKSPACE_ACCOUNTS | fromjson
    | type == "object" and length > 0
      and all(.[]; type == "object"
        and all(.client_id, .client_secret, .refresh_token; type == "string" and length > 0)
        and (.scopes | type == "array"))
      and (keys | all(test("^[A-Za-z0-9._-]+@[A-Za-z0-9.-]+$")))
      and has(env.USER_GOOGLE_EMAIL // "")' >/dev/null 2>&1; then
  echo "$me: GOOGLE_WORKSPACE_ACCOUNTS is not a map of accounts that includes USER_GOOGLE_EMAIL" >&2
  exit 65
fi

failed=0
while IFS= read -r email; do
  jq -nj --arg e "$email" '
    env.GOOGLE_WORKSPACE_ACCOUNTS | fromjson | .[$e]
    | {client_id, client_secret, refresh_token, grant_type: "refresh_token"}
    | to_entries | map("\(.key)=\(.value | @uri)") | join("&")' >"$work/body"
  rc=0
  status="$(curl -s --connect-timeout 5 --max-time 15 -o "$work/answer" -w '%{http_code}' \
    --data-binary "@$work/body" "$GOOGLE_TOKEN_URL" 2>/dev/null)" || rc=$?
  rm -f -- "$work/body"
  if [ "$rc" -ne 0 ]; then
    why="Google unreachable (curl $rc)"
  elif [ "$status" != 200 ]; then
    why="Google refused the refresh token (HTTP $status: $(jq -r '.error // "no reason"' "$work/answer" 2>/dev/null | tr -cd '[:alnum:]_ -' | cut -c1-80))"
  elif ! jq --arg e "$email" '
      (env.GOOGLE_WORKSPACE_ACCOUNTS | fromjson | .[$e].scopes) as $scopes
      | if (.access_token | type) == "string" and (.expires_in | type) == "number"
        then {token: .access_token, scopes: $scopes,
              expiry: (now + .expires_in | floor | todate | rtrimstr("Z"))}
        else error("shape") end' "$work/answer" >"$work/token" 2>/dev/null; then
    why="Google answered without an access token"
  else
    mv -- "$work/token" "$dir/$email.json"
    continue
  fi
  echo "$me: $email: $why" >&2
  if [ "$email" = "$USER_GOOGLE_EMAIL" ]; then failed=1; fi
done < <(jq -nr 'env.GOOGLE_WORKSPACE_ACCOUNTS | fromjson | keys[]')

printf '%s' "$USER_GOOGLE_EMAIL" >"$dir/default-account"
exit "$failed"

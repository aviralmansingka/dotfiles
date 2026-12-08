# TB URL Router

Makes a clicked web link open in a Rex floating layer that runs
`terminal-browser`, so a page appears as a floating window instead of a new
Chrome tab. Chrome stays the fallback for hosts you list.

Opt-in. `install.sh` does not run it, because it changes the machine's default
http/https handler.

## Why a router app exists

- pi draws links as OSC 8 hyperlinks. The terminal owns the click, not pi.
- Rex has no link-open hook (`~/.config/rex/init.lua` and its client actions
  have none), so it hands the URL to macOS.
- `terminal-browser` declares no `CFBundleURLTypes`, so macOS can never route a
  link to it directly. A handler app in between is the only path.

## Install

```sh
scripts/install-tb-router           # build, install, register, set default
scripts/install-tb-router --check   # which app owns http and https
scripts/install-tb-router --reset   # hand http and https back to Chrome
```

The installer builds two small Objective-C binaries into a local `build`
directory under `macos/tb-url-router` (gitignored, never committed), installs `TB URL Router.app` in
`~/Applications`, copies `scripts/tb-router` to `~/.local/bin`, writes the
config below when absent, and calls `LSSetDefaultHandlerForURLScheme` for
`http` and `https`.

`swiftc` from the Command Line Tools cannot build against the macOS 26 SDK
here (`~Copyable` swiftinterface errors), so both tools are Objective-C and
build with `clang`.

## Config

`~/.config/tb-router.json`, overridable with `TB_ROUTER_CONFIG`:

```json
{
  "session": "dotfiles",
  "fallbackApp": "Google Chrome",
  "fallbackHosts": "accounts.google.com google.com console.cloud.google.com"
}
```

- `session` takes a Rex label or a `session:<uuid>`. `TB_ROUTER_SESSION`
  overrides it, which is what an agent inside Rex should set.
- `fallbackHosts` is space separated. A URL opens in `fallbackApp` when its
  host equals an entry or ends with `.<entry>`.
- `passkeyFallback` defaults to `true`. After the layer opens, the router probes
  the page and hands it to `fallbackApp` when the page asks for a passkey.
- `layerBounds` defaults to `0.1,0.1,0.8,0.7`, the `[x, y, w, h]` fractions of
  the window the layer covers.
- `layerFocus` defaults to `true`, which makes the window active and focuses the
  browser block. Set it to `false` to leave focus where it was.

## Managing the layer

A router layer is an ordinary Rex floating layer, so the existing shortcuts work
on it unchanged:

| Shortcut | Action |
| --- | --- |
| `cmd+shift+j` / `cmd+shift+k` | cycle floating layers, hiding the rest |
| `ctrl+a>m` | minimize the focused layer |
| `ctrl+a>shift+m` | minimize every layer |
| `cmd+shift+=` / `cmd+shift+-` | grow or shrink the focused block |

Because `layerFocus` is on, a freshly opened page is the focused layer, so a
cycle or minimize acts on it straight away.

## Passkey fallback

terminal-browser cannot use passkeys: it reports
`isUserVerifyingPlatformAuthenticatorAvailable() === false` and ships no
entitlements for platform authenticators. So a passkey login can never finish
in the layer.

After a layer opens, `tb-router` waits for the browser key, then evaluates a
probe in the page:

```js
needsPasskey = !!document.querySelector('input[autocomplete*="webauthn" i]')
            || (/(passkey|security key|touch id|windows hello)/.test(bodyText)
                && !!document.querySelector('input[type=password]'))
```

`true` closes the layer, opens the URL in `fallbackApp`, and logs
`passkey-fallback`. Set `"passkeyFallback": "false"` to keep every link in the
layer.

## Driving Chrome as an agent

The CLI that drives terminal-browser also drives Chrome over CDP, so the agent
keeps the same snapshot/click/fill vocabulary after a fallback:

```sh
"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome" \
  --remote-debugging-port=9222 --user-data-dir="$HOME/.cache/chrome-agent" &
agent-browser --session vanta connect 9222
agent-browser --session vanta open https://app.vanta.com
agent-browser --session vanta snapshot
```

Use a separate `--user-data-dir` so the debug port does not touch the everyday
Chrome profile. Passkeys work there, because Chrome owns the platform
authenticator that terminal-browser lacks.

## Flow

1. macOS launches `TB URL Router` with the URL as a `kAEGetURL` apple event, or
   with `kAEOpenDocuments` for a local file.
2. The app runs `tb-router <url>` and quits after 1.5 seconds.
3. `tb-router` resolves the target tab, then adds a tab to the browser that
   already lives there. Only a window with no browser gets a new floating layer,
   and that layer is created in the same window.
4. Any failure opens the URL in `fallbackApp`.

## One tab, always

The page never appears in whichever window Rex calls active. The window is
resolved in this order:

1. `REX_BLOCK`, when the caller runs inside Rex: the window that owns the
   caller's own block. An agent therefore always lands in its own tab.
2. `~/.local/state/tb-router/tab`, the two-line pin (`session`, `window`)
   written by the last caller. A click handled by LaunchServices has no block,
   so it inherits the pinned tab.
3. `active_window_id`, as a last resort.

Inside that window the router reuses the browser already open there
(`terminal-browser new-tab --browser <key>`), so a click never spawns a second
browser in the same tab. Splits are gone: `rex split` anchors through the pane
that asks, not the pane you are reading, and it opened pages at a 231% zoom.

Every decision appends one line to
`~/.local/state/tb-router/claims.log` (`layer`, `fallback`,
`layer-failed`).

## Limits

- macOS only. Linux hosts would need an equivalent `xdg-open` handler.
- Local HTML files open in a layer too. The app declares `public.html` and
  `public.xhtml` as Viewer types and handles `kAEOpenDocuments`, so
  double-clicking an `.html` file or running `open file.html` reaches
  `tb-router` as a `file://` URL. Without both pieces macOS answers "TB URL
  Router cannot open files in the 'HTML text' format".
- The layer opens in the configured session, not necessarily the tab you
  clicked in: macOS gives the handler no Rex context and System Events window
  titles are unavailable without accessibility permissions.
- The router cannot fix passkey logins. `terminal-browser` reports
  `isUserVerifyingPlatformAuthenticatorAvailable() === false`, so keep
  passkey-gated hosts in `fallbackHosts`.
- A URL containing `"`, `\` or a newline goes to the fallback browser.

## terminal-browser operations

Agents open pages with `/tb <url>` (`pi/.pi/agent/prompts/tb.md`) and call
`~/.local/bin/tb-router <url>` rather than opening Chrome. Never call
`terminal-browser open --split`.

The terminal-browser skill is the app's own copy, not repo content. Keep
`TERMINAL_BROWSER_FPS` unset everywhere (upstream issue #102: fps 60 silently
disables throttling and renders at the display rate). Ubuntu 24.04 hosts need
one interactive `terminal-browser setup`
(sudo) for the AppArmor userns profile.

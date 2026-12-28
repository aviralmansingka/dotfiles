# Tag Cody from Slack

Tagging `@Cody` in a mapped Slack channel is the same as `@commander` in Holotable. If a live
commander session holds the actor, it answers; otherwise the lab's `mission-dispatch-commander`
hands it to Cody's `commander` tab in Rex, and opens that tab if it is closed. His reply goes into the same Slack thread, posted as
the app.

Your direct messages with Cody are mapped to `commander`, a conversation with him: your top-level
posts reach him
without a tag, and he answers at the top level from one session that remembers the channel. Each
project's own chat is `comms/PROJECT` on the bus; it shows in that same Slack conversation until you
map it to one of its own. In a
thread there he stays out until you tag him in a reply; after that he answers every reply in that
thread, and only there. Your untagged reply under a post of his own still reaches him, and he
answers it at the top level. Top-level answers show 👀 on your post but no "is thinking…" status.

Cody runs on the lab with a shell, so only people listed under `users:` in `slack.yaml` can wake
him or any other agent; anyone else's tag stays plain text. Map a private channel of people you
trust with that, never a Slack Connect channel.

1. **Slack app (browser).** At api.slack.com/apps, either **Create New App → From a manifest** or
   open the existing app's **App Manifest**, paste `go/mission/slack-app.yaml`, save, and
   **Install/Reinstall to Workspace**. Copy the bot token (`xoxb-`) from **OAuth & Permissions**,
   and create an app-level token (`xapp-`) with `connections:write` under **Basic Information**.
2. **Tokens (lab).** Run this on the lab. Paste the `xapp-` token, press Enter, paste the `xoxb-`
   token, press Enter; nothing shows as you paste. `put-env` refuses typed input, so keep the pipe:

   ```sh
   (
     read -rs app && read -rs bot &&
       printf 'MISSION_SLACK_APP_TOKEN=%s\nMISSION_SLACK_BOT_TOKEN=%s\n' "$app" "$bot" |
       openbao-hosts put-env host/homelab/mission-slack
   )
   ```

   Expect one `wrote secret/host/homelab/mission-slack …` line, with no values in it.
3. **Map and switch (Slack, then lab).** In `~/.config/mission/slack.yaml` on the lab, write
   `channels: {C0123ABC: general, D0789GHI: commander}` and `users: {U0456DEF: avirus}`: your member ID (Slack profile,
   **Copy member ID**) maps to your bus id, which is `$USER` on the lab. Cody becomes
   `avirus/commander`; add `commander: <id>` to pick another. The `D…` ID is your direct message
   with Cody: open it under **Apps** in Slack and copy the channel ID from its details. Direct
   messages from anyone else stay unmapped, so Cody ignores them. Run `/invite @Cody` in each
   mapped channel, then `cd ~/dotfiles && git pull --ff-only && just switch`.
4. **Check.** In a mapped channel, post `@Cody what's running?`. Expect "is thinking…" (or 👀) in
   the thread, then a threaded reply from Cody. On the lab, this shows your tag and
   `<you>/commander`'s answer:

   ```sh
   mission read general --last 2
   ```

If it fails:

- No 👀 and no status: run `journalctl --user -u mission-slack`. "maps no single person" means
  `slack.yaml` needs `commander:`. Check that the channel is mapped and Cody is in it. Socket Mode
  does not replay events sent while the bridge was down, so tag Cody again.
- 👀 but no reply: run `journalctl --user -u mission-dispatch-commander`. A
  `… couldn't start: <reason>` reply in the thread gives the harness error.
- The reply shows as `COM …/commander` instead of Cody: `slack.yaml`'s commander is not the actor
  that answered. Fix `users:` or `commander:`.

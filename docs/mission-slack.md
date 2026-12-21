# Tag Cody from Slack

Tagging `@Cody` in a mapped Slack channel is the same as `@commander` in Holotable. If a live
commander session holds the actor, it answers; otherwise the lab's `mission-dispatch-commander`
cold-wakes Cody with `mission-commander.md`. His reply goes into the same Slack thread, posted as
the app. Slack DMs to the app are not bridged.

A channel mapped to `commander` is a conversation with Cody: your top-level posts reach him
without a tag, and he answers at the top level from one session that remembers the channel. In a
thread there he stays out until you tag him; after that he answers every reply in that thread,
and only there. Top-level answers show 👀 on your post but no "is thinking…" status.

Cody runs on the lab with a shell, so only people listed under `users:` in `slack.yaml` can wake
him or any other agent; anyone else's tag stays plain text. Map a private channel of people you
trust with that, never a Slack Connect channel.

1. **Slack app (browser).** At api.slack.com/apps, either **Create New App → From a manifest** or
   open the existing app's **App Manifest**, paste `go/mission/slack-app.yaml`, save, and
   **Install/Reinstall to Workspace**. Copy the bot token (`xoxb-`) from **OAuth & Permissions**,
   and create an app-level token (`xapp-`) with `connections:write` under **Basic Information**.
2. **Tokens (lab).** Run `openbao-hosts put-env host/homelab/mission-slack`, paste
   `MISSION_SLACK_APP_TOKEN=xapp-…` and `MISSION_SLACK_BOT_TOKEN=xoxb-…` on two lines, then press
   Ctrl-D. Expect one `wrote secret/host/homelab/mission-slack …` line, with no values in it.
3. **Map and switch (Slack, then lab).** In `~/.config/mission/slack.yaml` on the lab, write
   `channels: {C0123ABC: general, C0789GHI: commander}` and `users: {U0456DEF: avirus}`: your member ID (Slack profile,
   **Copy member ID**) maps to your bus id, which is `$USER` on the lab. Cody becomes
   `avirus/commander`; add `commander: <id>` to pick another. Run `/invite @Cody` in each mapped
   channel, then `cd ~/dotfiles && git pull --ff-only && just switch`.
4. **Check.** In a mapped channel, post `@Cody what's running?`. Expect "is thinking…" (or 👀) in
   the thread, then a threaded reply from Cody. On the lab, this shows your tag and
   `<you>/commander`'s answer:

   ```sh
   mission read general --last 2
   ```

**Cloud bus.** Set `fleet.mission.bus = "cloud";` in `nix/hosts/homelab.nix` and run `just switch`.
The lab then runs only its dispatcher (Cody and the mission crew), against Postgres from `shared/mission-cloud`. Slack goes
to Modal: follow [the Modal README, step 5](../infra/modal/mission/README.md#5-slack), then run
`just mission-cloud-deploy`. Modal's sweep leaves `commander` and the crew to the lab
(`infra/modal/mission/dispatch.yaml`), so it never answers as Cody or a trooper. A tag stays queued, with no
👀 and no status, until the lab's dispatcher is back, however long that takes. Then Cody answers
with the whole thread.

If it fails:

- No 👀 and no status: run `journalctl --user -u mission-slack`. "maps no single person" means
  `slack.yaml` needs `commander:`. Check that the channel is mapped and Cody is in it. On the local
  bus, Socket Mode does not replay events sent while the bridge was down, so tag Cody again.
- 👀 but no reply: run `journalctl --user -u mission-dispatch-commander`. A
  `… couldn't start: <reason>` reply in the thread gives the harness error.
- The reply shows as `COM …/commander` instead of Cody: `slack.yaml`'s commander is not the actor
  that answered. Fix `users:` or `commander:`.

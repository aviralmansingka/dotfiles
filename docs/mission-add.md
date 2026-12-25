# Add a mission

Write a brief, define the mission from it, start its crew, and watch it run.

1. Register the checkout once per host, unless `mission repo list` shows it.

   ```sh
   mission repo add REPO --checkout ~/REPO --tracker github --github-repo OWNER/REPO
   mission repo add REPO --checkout ~/REPO --tracker linear --linear-team KEY
   ```

2. Write the brief, for example `brief.md`. Give each step instructions, acceptance
   and checks. `mission checks` lists the presets. Run every `cmd:` check in the
   checkout first. A checkpoint stops after its step until you accept it.
   Steps run one after another. `needs: [S01]` makes a step wait only for the steps it
   names, and `needs: []` for none, so independent steps can run at the same time.

   ```yaml
   ---
   title: Add a greeting
   kind: implementation
   goal: hello.txt says hello and a check proves it.
   labels: {captain_model: sonnet}
   steps:
     - id: S01
       title: Write hello.txt
       instructions: Create hello.txt containing the word hello.
       acceptance: hello.txt exists and contains hello.
       checks: ["cmd:grep -q hello hello.txt"]
       labels: {harness: claude, model: sonnet}
   checkpoints:
     - {id: C01, after: S01, kind: human, question: "Ship the greeting?"}
   ---
   Context for the captain: keep it to one file.
   ```

3. Define the mission and read it back.

   ```sh
   mission define REPO/SLUG --file brief.md
   mission steps REPO/SLUG
   ```

4. Start it. The captain opens as a tab in its project's Rex session, also when you
   start it from outside Rex. The session is named after the project in
   `mission project list`, or after the repository when no project covers the mission.
   Without a Rex server on the machine the captain runs headless and logs to
   `$MISSION_STATE/missions/REPO/SLUG/artifacts/sortie-1/captain.log`.

   ```sh
   mission start REPO/SLUG
   ```

5. Watch it. `mission holotable` shows the same channel, `m/REPO/SLUG`, as a TUI.

   ```sh
   mission list
   mission steps REPO/SLUG
   mission tail m/REPO/SLUG --last 20
   mission inbox
   ```

6. Check it worked: `mission list` prints `REPO/SLUG running · sortie 1/3 · captain
   captain-SLUG` and the channel shows `started`. Failures, questions and checkpoints
   reach your inbox; for `needs C01` and other changes see [mission-adjust.md](mission-adjust.md).

## Use an existing issue or ticket

Label the GitHub issue or Linear ticket `mission`. Within a minute it is in `mission list` and
on Holotable's Missions page, `ready` and not started. Nothing else is needed: skip steps 2 and 3.

- Its sub-issues are the steps, in order. Without sub-issues, the whole issue is one step.
- A list under `## Needs` in a sub-issue names the steps it waits for, such as `- S01`, or
  `- none`. Without it, a step waits for the one before it.
- Text under `## Goal` is the goal and under `## Brief` the brief. Without those headings, a
  first paragraph of one line is the goal and the rest is the brief.
- To pick the handle on GitHub, end the body with `<!-- mission {"handle":"REPO/SLUG"} -->`, using a
  slug no mission has used. Otherwise it is the title and number, such as `REPO/fix-login-12`.
- Edit, add steps or close it in the tracker; the mission follows. If it can't run as
  written, a comment on it says why.

Leave the label off an issue that only groups other issues: its sub-issues would become steps.

## If it fails

`repo_not_registered` means step 1 was skipped. `invalid_mission`
names the missing brief field. `forbidden` means `MISSION_ACTOR` or `--as` is set
to a crew profile; only the general (no profile) starts a mission. A captain that
dies without Rex leaves its reason in `captain.log`.

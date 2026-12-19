# Adjust a running mission

Change, pause, steer, accept or cancel a mission while its crew works. Run each
command as the general: no `--as` and no `MISSION_ACTOR`.

1. See where it stands: `mission list`, then `mission steps REPO/SLUG`.

2. Edit steps that have not merged, including a step's `harness` and `model` labels
   or the mission's `captain_model`: change `brief.md` and define it again. Merged
   and running steps are frozen (`busy`). A step uses new labels on its next run,
   the captain on resume. An edit also makes a running step's `complete` fail with
   `brief_changed`; the crew then reruns it, spending one attempt.

   ```sh
   mission define REPO/SLUG --file brief.md
   ```

3. Stop the crew, and resume it later. Claims and sessions are kept and no attempt
   is spent. `still_stopping` means a harness is still exiting: resume again soon.

   ```sh
   mission stop REPO/SLUG --note "Pausing for the release freeze"
   mission resume REPO/SLUG
   ```

4. Retry a failed step from its base, saying what to do differently. It starts the
   run itself. A failed or canceled mission needs `mission reopen REPO/SLUG` instead.

   ```sh
   mission retry REPO/SLUG S02 --note "Create README.md before editing it"
   ```

5. Steer the captain in the mission channel, or in a step's thread by its message id.
   Crew questions arrive in your inbox; answer one by replying to it.

   ```sh
   mission post m/REPO/SLUG "@captain-SLUG do S03 before S02"
   mission reply ID "@captain-SLUG keep the old flag as an alias"
   mission inbox --reason decision
   mission reply ID "Keep the old flag"
   ```

6. Accept a checkpoint after reading its evidence. This merges the checked step
   without rerunning its checks.

   ```sh
   mission accept REPO/SLUG C01 --note "Read the diff; ship it"
   ```

7. Cancel a mission you no longer want. Claims are released; history is kept.

   ```sh
   mission cancel REPO/SLUG --note "Superseded by the new plan"
   ```

8. Check it worked: `mission list` shows the new state (`stopped`, `running`,
   `succeeded` or `canceled`) and `mission tail m/REPO/SLUG --last 5` the event.

If it fails: `forbidden` means a crew profile is set; unset `MISSION_ACTOR`. For
`retry`, `claim_held` means a run holds the step, `attempts_spent` that its budget
is gone, and `not_retryable` that it has no failed or stale run. `invalid_move`
names the states the command accepts.

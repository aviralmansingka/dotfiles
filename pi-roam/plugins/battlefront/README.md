# Battlefront

The missions kanban board in Pi Roam: one card per mission in the lanes **Your call**, **Running**, **Ready** and
**Done**, read live from the mission bus.

## What it adds

- The **Battlefront** app (in the app switcher, and on Home as a tile), at `?app=aviral.battlefront.app`.
- The route `GET /x/aviral.battlefront/board`, which runs `mission list --json` on this machine and answers the cards
  the app draws. The board caches one answer for 2.5 seconds; the page refreshes every 5 seconds.

The lane rule matches the Go missionboard (`go/mission/internal/app/missionboard`): a mission is in *Your call* when a
checkpoint, a review, a question or a failure waits on a person; *Done* when succeeded or canceled; *Running* when
running, retrying, parked or merging; *Ready* otherwise. Nothing is written to the bus: this first version is a
read-only board.

## Develop

```sh
npm install --ignore-scripts
npm run format
npm run check
npm test
```

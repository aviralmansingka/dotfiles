# Development Workspace Context

Terms for Neovim workspace tabs and the Rex sessions that host agents, with Neovim authoritative for interactive workspace identity.

## Language

**Workspace Tab**:
A Neovim tab that owns a folder identity and its Tab Buffers. It exists independently of any multiplexer and is the authority for that folder identity.
_Avoid_: project tab, worktree tab

**Unbound Tab**:
A normal Neovim tab with no folder identity.
_Avoid_: workspace tab

**Tab Buffer**:
A normal listed buffer recorded as a member of a Workspace Tab. Membership is established by entering the buffer from that tab and remains until the buffer is deleted.
_Avoid_: global buffer, visible buffer

**Global Buffer**:
A normal listed buffer in Neovim's process-wide buffer registry, regardless of Workspace Tab membership.
_Avoid_: tab buffer

**Repository Session**:
The Rex session that hosts a Git repository's agents. Its primary checkout and every linked worktree open as tabs inside it; a worktree never gets a Rex session of its own.
_Avoid_: Neovim workspace, workspace tab, worktree session

**Worktree**:
A linked Git checkout under `~/.local/share/rex/worktrees/<repo>/`, created by the pi `worktree` tool or `gh-dash-open-pr` and opened as one labelled tab in the Repository Session. Removal after ship belongs to `/cleanup`.
_Avoid_: workspace

**Durable Session**:
The one user-addressable pi session a non-`main` Worktree owns: the pi running in that Worktree's tab. Short-lived subagents are not Durable Sessions.
_Avoid_: workspace, spinoff session, picker child

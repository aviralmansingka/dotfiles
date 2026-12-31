// Battlefront on the page: the missions kanban board (Your call, Running, Ready, Done), read from the board route,
// with a Home tile. One column per lane on a wide screen; on a phone one lane at a time, picked with a row of tabs.
import { defineFacet, Translations } from "@earendil-works/pi-roam/v1";
import {
	type AppProps,
	appView,
	ErrorLine,
	homePath,
	useMessages,
	useNarrowViewport,
} from "@earendil-works/pi-roam/v1/web";
import type { HomeTileProps, PixelGlyph } from "@earendil-works/pi-roam/v1/web/home";
import { homePart } from "@earendil-works/pi-roam/v1/web/home";
import { useCallback, useEffect, useLayoutEffect, useState } from "react";
import type { Board, BoardCard, Lane } from "./board.ts";
import { BattlefrontApp, BOARD_PATH } from "./contract.ts";
import { messages } from "./messages.ts";
import { battlefrontPlugin } from "./plugin.ts";

const REFRESH_MS = 5000;

const LANES: readonly { id: Lane; name: string; icon: string; color: string }[] = [
	{ id: "call", name: "Your call", icon: "◆", color: "var(--semantic-color-text-warning, #d79921)" },
	{ id: "running", name: "Running", icon: "◉", color: "var(--semantic-color-text-info, #458588)" },
	{ id: "ready", name: "Ready", icon: "○", color: "var(--semantic-color-text-secondary)" },
	{ id: "done", name: "Done", icon: "✓", color: "var(--semantic-color-text-success, #98971a)" },
];

const GLYPH: PixelGlyph = {
	columns: 5,
	cells: [
		[0, 0, "coral"],
		[1, 0, "coral"],
		[2, 0, "coral"],
		[0, 2, "yellow"],
		[1, 2, "yellow"],
		[2, 2, "yellow"],
		[0, 4, "blue"],
		[1, 4, "blue"],
		[2, 4, "blue"],
		[4, 0, "cyan"],
		[4, 2, "cyan"],
		[4, 4, "cyan"],
	],
};

type Load =
	| { readonly kind: "loading" }
	| { readonly kind: "ready"; readonly board: Board; readonly at: number }
	| { readonly kind: "failed"; readonly message: string };

export default defineFacet((_host, self) => {
	appView(self, {
		id: BattlefrontApp,
		title: messages.message("app"),
		icon: viewColumnIcon,
		component: BattlefrontAppView,
	});
	homePart(self, { slot: "tile", part: battlefrontPlugin.id("tile"), component: BattlefrontTile });
	self.contribute(Translations, messages.translations);
});

/** The app's icon: three columns of the board. */
function viewColumnIcon(props: { readonly size?: number }) {
	const s = props.size ?? 20;
	return (
		<svg width={s} height={s} viewBox="0 0 24 24" fill="currentColor" aria-hidden="true">
			<path d="M3 5h5v14H3V5zm6.5 0h5v9h-5V5zm6.5 0h5v12h-5V5z" />
		</svg>
	);
}

/** Tells Home about the Battlefront tile, and draws nothing itself. */
function BattlefrontTile({ onTile }: HomeTileProps) {
	const { t } = useMessages(messages);
	const title = t("tile");
	useLayoutEffect(() => {
		onTile({ title, glyph: GLYPH, path: homePath([], BattlefrontApp) });
	}, [onTile, title]);
	return null;
}

function BattlefrontAppView(_props: AppProps) {
	const narrow = useNarrowViewport();
	const [load, setLoad] = useState<Load>({ kind: "loading" });
	const [lane, setLane] = useState<Lane | null>(null);
	const [showDone, setShowDone] = useState(false);
	const [open, setOpen] = useState<string | null>(null);
	const [tick, setTick] = useState(0);

	useEffect(() => {
		let live = true;
		const read = () => {
			fetch(`${BOARD_PATH}?t=${tick}`, { headers: { accept: "application/json" }, credentials: "same-origin" })
				.then(async (response) => {
					const body = (await response.json()) as
						| { ok: true; board: Board; at: number }
						| { ok: false; error: string };
					if (!live) return;
					if (body.ok) setLoad({ kind: "ready", board: body.board, at: body.at });
					else setLoad({ kind: "failed", message: body.error });
				})
				.catch((error: unknown) => {
					if (live) setLoad({ kind: "failed", message: error instanceof Error ? error.message : String(error) });
				});
		};
		read();
		const timer = setInterval(read, REFRESH_MS);
		return () => {
			live = false;
			clearInterval(timer);
		};
	}, [tick]);

	const byLane = useCallback(
		(id: Lane): BoardCard[] => (load.kind === "ready" ? load.board.cards.filter((card) => card.lane === id) : []),
		[load],
	);
	const counts: Record<Lane, number> = {
		call: byLane("call").length,
		running: byLane("running").length,
		ready: byLane("ready").length,
		done: byLane("done").length,
	};

	const visibleLanes = LANES.filter((l) => l.id !== "done" || showDone);
	const phoneLane: Lane = lane ?? (counts.call > 0 ? "call" : counts.running > 0 ? "running" : "ready");

	return (
		<div
			style={{
				height: "100%",
				overflow: "auto",
				padding: "var(--semantic-dimension-space-padding-medium)",
				color: "var(--semantic-color-text-primary)",
				background: "var(--semantic-color-background-canvas)",
				boxSizing: "border-box",
			}}
		>
			<header
				style={{
					display: "flex",
					alignItems: "baseline",
					gap: "var(--semantic-dimension-space-gap-small)",
					marginBottom: "var(--semantic-dimension-space-gap-medium)",
				}}
			>
				<strong style={{ fontSize: 18 }}>Battlefront</strong>
				<span style={{ color: "var(--semantic-color-text-secondary)", fontSize: 13 }}>
					{load.kind === "ready"
						? `${load.board.cards.length} missions · updated ${new Date(load.at).toLocaleTimeString()}`
						: load.kind === "loading"
							? "Loading…"
							: "Unavailable"}
				</span>
				<button
					type="button"
					onClick={() => {
						setLoad({ kind: "loading" });
						setTick((n) => n + 1);
					}}
					style={{
						marginLeft: "auto",
						padding: "4px 10px",
						border: "1px solid var(--semantic-color-border-secondary)",
						borderRadius: "var(--semantic-dimension-radius-small)",
						background: "transparent",
						color: "inherit",
						cursor: "pointer",
					}}
				>
					Refresh
				</button>
			</header>

			{load.kind === "failed" && <ErrorLine text={load.message} />}

			{narrow ? (
				<>
					<div style={{ display: "flex", gap: 6, overflowX: "auto", marginBottom: 12 }}>
						{LANES.map((l) => (
							<button
								key={l.id}
								type="button"
								onClick={() => setLane(l.id)}
								style={{
									flex: "0 0 auto",
									padding: "8px 12px",
									borderRadius: 999,
									border: `1px solid ${phoneLane === l.id ? l.color : "var(--semantic-color-border-secondary)"}`,
									background:
										phoneLane === l.id
											? "var(--semantic-color-background-fill-ghost-neutral-hover)"
											: "transparent",
									color: "inherit",
									fontSize: 14,
								}}
							>
								{l.icon} {l.name} · {counts[l.id]}
							</button>
						))}
					</div>
					<div style={{ display: "flex", flexDirection: "column", gap: 10 }}>
						{byLane(phoneLane).map((card) => (
							<Card
								key={card.handle}
								card={card}
								open={open === card.handle}
								onToggle={() => setOpen(open === card.handle ? null : card.handle)}
							/>
						))}
						{byLane(phoneLane).length === 0 && load.kind === "ready" && (
							<span style={{ color: "var(--semantic-color-text-secondary)" }}>No missions here.</span>
						)}
					</div>
				</>
			) : (
				<div style={{ display: "flex", gap: 12, alignItems: "flex-start", minWidth: 0 }}>
					{visibleLanes.map((l) => (
						<section
							key={l.id}
							style={{
								flex: "1 1 0",
								minWidth: 200,
								background: "var(--semantic-color-background-fill-ghost-neutral-hover)",
								borderRadius: "var(--semantic-dimension-radius-small)",
								padding: 10,
							}}
						>
							<div style={{ display: "flex", alignItems: "center", gap: 6, marginBottom: 8 }}>
								<span style={{ color: l.color }}>{l.icon}</span>
								<strong style={{ fontSize: 13 }}>{l.name}</strong>
								<span style={{ color: "var(--semantic-color-text-secondary)", fontSize: 12 }}>
									{counts[l.id]}
								</span>
							</div>
							<div style={{ display: "flex", flexDirection: "column", gap: 8 }}>
								{byLane(l.id).map((card) => (
									<Card
										key={card.handle}
										card={card}
										open={open === card.handle}
										onToggle={() => setOpen(open === card.handle ? null : card.handle)}
									/>
								))}
								{byLane(l.id).length === 0 && load.kind === "ready" && (
									<span style={{ color: "var(--semantic-color-text-secondary)", fontSize: 12 }}>Empty</span>
								)}
							</div>
						</section>
					))}
					{!showDone && (
						<div style={{ flex: "0 0 auto", paddingTop: 4 }}>
							<button
								type="button"
								onClick={() => setShowDone(true)}
								style={{
									padding: "6px 10px",
									border: "1px solid var(--semantic-color-border-secondary)",
									borderRadius: "var(--semantic-dimension-radius-small)",
									background: "transparent",
									color: "inherit",
									cursor: "pointer",
								}}
							>
								✓ Done · {counts.done}
							</button>
						</div>
					)}
				</div>
			)}
		</div>
	);
}

function Card({
	card,
	open,
	onToggle,
}: {
	readonly card: BoardCard;
	readonly open: boolean;
	readonly onToggle: () => void;
}) {
	const percent = card.total > 0 ? Math.round((card.passed / card.total) * 100) : 0;
	return (
		<div
			style={{
				border: "1px solid var(--semantic-color-border-secondary)",
				borderRadius: "var(--semantic-dimension-radius-small)",
				padding: 10,
				background: "var(--semantic-color-background-canvas)",
			}}
		>
			<button
				type="button"
				onClick={onToggle}
				style={{
					display: "block",
					width: "100%",
					textAlign: "left",
					padding: 0,
					border: "none",
					background: "transparent",
					color: "inherit",
					cursor: "pointer",
					font: "inherit",
				}}
			>
				<div style={{ fontSize: 13, fontWeight: 600, lineHeight: 1.3 }}>{card.title}</div>
				<div style={{ fontSize: 11, color: "var(--semantic-color-text-secondary)", marginTop: 2 }}>
					{card.handle}
				</div>
				<div style={{ display: "flex", alignItems: "center", gap: 6, marginTop: 6, fontSize: 11 }}>
					<span
						style={{
							padding: "1px 6px",
							borderRadius: 999,
							border: "1px solid var(--semantic-color-border-secondary)",
							color: "var(--semantic-color-text-secondary)",
						}}
					>
						{card.status}
					</span>
					<span style={{ color: "var(--semantic-color-text-secondary)" }}>
						{card.passed}/{card.total} steps
					</span>
				</div>
				<div
					style={{
						height: 4,
						borderRadius: 2,
						background: "var(--semantic-color-border-secondary)",
						marginTop: 6,
						overflow: "hidden",
					}}
				>
					<div
						style={{
							width: `${percent}%`,
							height: "100%",
							background: "var(--semantic-color-text-info, #458588)",
						}}
					/>
				</div>
				{card.pendingReview && (
					<div style={{ fontSize: 12, marginTop: 6, color: "var(--semantic-color-text-warning, #d79921)" }}>
						◆ {card.pendingReview.id} · {card.pendingReview.question || "Checkpoint waits for you"}
					</div>
				)}
				{card.parked && (
					<div style={{ fontSize: 12, marginTop: 6, color: "var(--semantic-color-text-secondary)" }}>
						Parked on {card.parked}
					</div>
				)}
			</button>
			{open && (
				<div
					style={{
						marginTop: 8,
						fontSize: 12,
						borderTop: "1px solid var(--semantic-color-border-secondary)",
						paddingTop: 8,
					}}
				>
					{card.goal && <div style={{ marginBottom: 6 }}>{card.goal}</div>}
					<ol style={{ margin: 0, paddingLeft: 18 }}>
						{card.steps.map((step) => (
							<li
								key={step.id}
								style={{
									color: step.status === "passed" ? "var(--semantic-color-text-secondary)" : "inherit",
									marginBottom: 2,
								}}
							>
								{step.id} · {step.title}{" "}
								<span style={{ color: "var(--semantic-color-text-secondary)" }}>({step.status})</span>
							</li>
						))}
					</ol>
					{card.ticket?.url && (
						<div style={{ marginTop: 6 }}>
							<a href={card.ticket.url} target="_blank" rel="noreferrer" style={{ color: "inherit" }}>
								{card.ticket.tracker} {card.ticket.id} ↗
							</a>
						</div>
					)}
					{card.nextCommand && (
						<code
							style={{
								display: "block",
								marginTop: 6,
								fontSize: 11,
								color: "var(--semantic-color-text-secondary)",
								whiteSpace: "pre-wrap",
								wordBreak: "break-word",
							}}
						>
							{card.nextCommand}
						</code>
					)}
				</div>
			)}
		</div>
	);
}

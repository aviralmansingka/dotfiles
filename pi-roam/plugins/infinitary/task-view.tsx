// A task's page: its key, how it stands, its goal and where its work is, live. Agents change tasks, so it only shows.

import { Chip, Heading, KeyValue, Link, Stack, Text } from "@earendil-works/elanor-react";
import { homePath, type ThingViewProps, useLinkHref, useMessages } from "@earendil-works/pi-roam/v1/web";
import type { ComponentProps, ReactNode } from "react";
import { DeckApp, type TaskKind } from "./contract.ts";
import styles from "./infinitary.module.css";
import { webMessages } from "./web-messages.ts";

/** What the page reads of a task: all of it. */
export const TASK_READ = [
	"key",
	"project",
	"goal",
	"status",
	"priority",
	"rigor",
	"parent",
	"branch",
	"worktree",
	"crew",
	"model",
	"repo",
	"card",
] as const;

/** Said for a field with no value. */
const NONE = "—";

/** A status' color; the others are neutral. */
const STATUS_SEMANTIC: Readonly<Record<string, ComponentProps<typeof Chip.Root>["semantic"]>> = {
	working: "positive",
	waiting: "warning",
	done: "positive",
};

/** The task's page (see the file's head). */
export function TaskScreen({ held }: ThingViewProps<typeof TaskKind, typeof TASK_READ>) {
	const task = held.data;
	const { t } = useMessages(webMessages);
	const href = useLinkHref();
	const code = (value: string) => (value === "" ? NONE : <code className={styles.key}>{value}</code>);
	return (
		<Stack align="stretch" data-infinitary-task={task.key} gap="large">
			<Stack align="center" direction="row" gap="small" wrap="wrap">
				<Heading className={styles.bigKey} level={1} size={1}>
					{task.key || NONE}
				</Heading>
				<Chip.Root
					data-infinitary-status={task.status}
					semantic={STATUS_SEMANTIC[task.status] ?? "neutral"}
					variant="soft"
				>
					<Chip.Label>{task.status === "" ? NONE : t("status", task.status)}</Chip.Label>
				</Chip.Root>
			</Stack>
			<Stack align="stretch" gap="xSmall">
				<Heading level={2} size={5}>
					{t("goalLabel")}
				</Heading>
				<Text className={styles.text}>{task.goal || NONE}</Text>
			</Stack>
			<KeyValue.Grid>
				<Field label={t("priorityLabel")}>{task.priority === "" ? NONE : t("priority", task.priority)}</Field>
				<Field label={t("rigorLabel")}>{task.rigor === "" ? NONE : t("rigor", task.rigor)}</Field>
				<Field label={t("projectLabel")}>{code(task.project)}</Field>
				<Field label={t("parentLabel")}>{code(task.parent)}</Field>
				<Field label={t("crewLabel")}>{task.crew || NONE}</Field>
				<Field label={t("modelLabel")}>{code(task.model)}</Field>
				<Field label={t("branchLabel")}>{code(task.branch)}</Field>
				<Field label={t("worktreeLabel")}>{code(task.worktree)}</Field>
				<Field label={t("repoLabel")}>{code(task.repo)}</Field>
				<Field label={t("cardLabel")}>
					{task.card === "" ? NONE : <Link href={href(homePath([], DeckApp))}>{t("openDeck")}</Link>}
				</Field>
			</KeyValue.Grid>
		</Stack>
	);
}

function Field({ label, children }: { readonly label: string; readonly children: ReactNode }) {
	return (
		<>
			<KeyValue.Key>{label}</KeyValue.Key>
			<KeyValue.Value className={styles.text}>{children}</KeyValue.Value>
		</>
	);
}

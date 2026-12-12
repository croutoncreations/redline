import { Action, ActionPanel, Color, Detail, Icon, List } from "@raycast/api";
import { useState, useRef } from "react";
import {
  ConnectionScreen,
  DashboardAction,
  RefreshAction,
} from "./components/shared";
import { getClient } from "./lib/connection";
import {
  buildSearchIndex,
  logCodeBlock,
  searchMatcher,
  safeArtifactURL,
} from "./lib/presentation";
import { useResource } from "./lib/use-resource";
import type { Run } from "./lib/types";

function DeliveryActions({ run }: { run: Run }) {
  return (
    <ActionPanel.Section title="Delivery">
      {(run.artifacts || []).map((artifact, index) => {
        const url = safeArtifactURL(artifact.url);
        return url ? (
          <Action.OpenInBrowser
            key={`${url}-${index}`}
            title={`Open ${artifact.label || "Delivery Artifact"}`}
            url={url}
          />
        ) : null;
      })}
      {run.summary && (
        <Action.CopyToClipboard
          title="Copy Result Summary"
          content={run.summary}
        />
      )}
      <Action.CopyToClipboard title="Copy Run ID" content={run.id} />
    </ActionPanel.Section>
  );
}

function RunLogs({ run, links }: { run: Run; links: boolean }) {
  const resource = useResource(async () => {
    const client = getClient();
    const [stdout, stderr] = await Promise.all([
      client.logs(run.id, "stdout"),
      client.logs(run.id, "stderr"),
    ]);
    return { stdout, stderr };
  });
  if (resource.error)
    return <ConnectionScreen error={resource.error} reload={resource.reload} />;
  return (
    <Detail
      navigationTitle="Run Logs"
      isLoading={resource.isLoading}
      markdown={`# Recent Run Logs\n\nLast 16 KiB per stream.\n\n## Standard Output\n\n${logCodeBlock(resource.data?.stdout)}\n\n## Standard Error\n\n${logCodeBlock(resource.data?.stderr)}`}
      actions={
        <ActionPanel>
          <RefreshAction reload={resource.reload} />
          <DashboardAction
            target={links ? { kind: "runs", id: run.id } : undefined}
          />
        </ActionPanel>
      }
    />
  );
}

export default function SearchJobs() {
  const capability = useRef<
    { origin: string; links: boolean; checkedAt: number } | undefined
  >(undefined);
  const resource = useResource(async () => {
    const client = getClient();
    const cached = capability.current;
    const checkLinks =
      !cached ||
      cached.origin !== client.origin ||
      Date.now() - cached.checkedAt >= 60_000;
    const [dashboard, runs, links] = await Promise.all([
      client.dashboard("search"),
      client.runs(),
      checkLinks ? client.supportsLinks() : cached.links,
    ]);
    if (checkLinks)
      capability.current = {
        origin: client.origin,
        links,
        checkedAt: Date.now(),
      };
    return {
      demo: dashboard.demo,
      links,
      ...buildSearchIndex(dashboard, runs),
    };
  }, 20_000);
  const [filter, setFilter] = useState("all");
  const [query, setQuery] = useState("");
  const refresh = () => {
    capability.current = undefined;
    return resource.reload();
  };
  if (resource.error)
    return (
      <ConnectionScreen
        error={resource.error}
        reload={refresh}
        isLoading={resource.isLoading}
      />
    );
  const links = resource.data?.links === true;
  const tasks = resource.data?.tasks || [];
  const matchText = searchMatcher(query);
  const runs = resource.data?.runs || [];
  const matches = (state: string) =>
    filter === "all" ||
    state === filter ||
    (filter === "running" && state === "preparing");
  return (
    <List
      navigationTitle={
        resource.data?.demo?.synthetic
          ? "Search Redline Jobs · DEMO"
          : "Search Redline Jobs"
      }
      isLoading={resource.isLoading}
      isShowingDetail
      filtering={false}
      onSearchTextChange={setQuery}
      searchBarPlaceholder="Search jobs, runs, and results…"
      searchBarAccessory={
        <List.Dropdown
          tooltip="Filter by State"
          value={filter}
          onChange={setFilter}
        >
          <List.Dropdown.Item title="All Work" value="all" />
          <List.Dropdown.Item title="Queued" value="queued" />
          <List.Dropdown.Item title="Running" value="running" />
          <List.Dropdown.Item title="Completed" value="completed" />
          <List.Dropdown.Item title="Failed" value="failed" />
          <List.Dropdown.Item title="Disabled" value="disabled" />
        </List.Dropdown>
      }
    >
      <List.EmptyView
        title="No Matching Work"
        description="Queue a job with Queue Redline Job, or change the search and state filter."
        actions={
          <ActionPanel>
            <DashboardAction />
            <RefreshAction reload={refresh} />
          </ActionPanel>
        }
      />
      <List.Section title="Jobs" subtitle="Current job definitions">
        {tasks
          .filter(
            ({ job, text }) =>
              matches(job.enabled ? job.state : "disabled") && matchText(text),
          )
          .map(({ job, markdown }) => {
            return (
              <List.Item
                key={`job-${job.id}`}
                id={`job-${job.id}`}
                title={job.name}
                keywords={[
                  job.id,
                  job.execution_profile_id,
                  job.provider_account_id || "",
                  job.dispatch_tier,
                ]}
                icon={Icon.List}
                accessories={[{ tag: job.enabled ? job.state : "disabled" }]}
                detail={<List.Item.Detail markdown={markdown} />}
                actions={
                  <ActionPanel>
                    {links && (
                      <DashboardAction target={{ kind: "jobs", id: job.id }} />
                    )}
                    <Action.Push
                      title="View Job"
                      icon={Icon.Eye}
                      target={
                        <Detail
                          markdown={markdown}
                          actions={
                            <ActionPanel>
                              <DashboardAction
                                target={
                                  links
                                    ? { kind: "jobs", id: job.id }
                                    : undefined
                                }
                              />
                            </ActionPanel>
                          }
                        />
                      }
                    />
                    <RefreshAction reload={refresh} />
                    <Action.CopyToClipboard
                      title="Copy Job ID"
                      content={job.id}
                    />
                  </ActionPanel>
                }
              />
            );
          })}
      </List.Section>
      <List.Section title="Recent Runs" subtitle="Latest 100 runs">
        {runs
          .filter(({ run, text }) => matches(run.state) && matchText(text))
          .map(({ run, title, markdown }) => {
            const color =
              run.state === "failed"
                ? Color.Red
                : run.state === "completed"
                  ? Color.Green
                  : Color.Orange;
            return (
              <List.Item
                key={`run-${run.id}`}
                id={`run-${run.id}`}
                title={title}
                keywords={[
                  run.id,
                  run.task_id,
                  run.provider_account_id,
                  run.summary || "",
                ]}
                icon={{
                  source:
                    run.state === "failed"
                      ? Icon.ExclamationMark
                      : run.state === "completed"
                        ? Icon.CheckCircle
                        : Icon.Clock,
                  tintColor: color,
                }}
                accessories={[{ tag: { value: run.state, color } }]}
                detail={<List.Item.Detail markdown={markdown} />}
                actions={
                  <ActionPanel>
                    {links && (
                      <DashboardAction target={{ kind: "runs", id: run.id }} />
                    )}
                    <Action.Push
                      title="View Run Result"
                      icon={Icon.Eye}
                      target={
                        <Detail
                          markdown={markdown}
                          actions={
                            <ActionPanel>
                              <DeliveryActions run={run} />
                              <Action.Push
                                title="View Run Logs"
                                icon={Icon.Terminal}
                                target={<RunLogs run={run} links={links} />}
                              />
                              <DashboardAction
                                target={
                                  links
                                    ? { kind: "runs", id: run.id }
                                    : undefined
                                }
                              />
                            </ActionPanel>
                          }
                        />
                      }
                    />
                    <DeliveryActions run={run} />
                    <Action.Push
                      title="View Run Logs"
                      icon={Icon.Terminal}
                      target={<RunLogs run={run} links={links} />}
                    />
                    <RefreshAction reload={refresh} />
                  </ActionPanel>
                }
              />
            );
          })}
      </List.Section>
    </List>
  );
}

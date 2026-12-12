import {
  Action,
  ActionPanel,
  Color,
  Icon,
  List,
  showToast,
  Toast,
} from "@raycast/api";
import { useRef, useState } from "react";
import {
  ConnectionScreen,
  DashboardAction,
  RefreshAction,
  reportError,
} from "./components/shared";
import { getClient } from "./lib/connection";
import { providerMarkdown, providerState } from "./lib/presentation";
import { useResource } from "./lib/use-resource";

export default function Status() {
  const resource = useResource(() => getClient().dashboard(), 20_000);
  const [changing, setChanging] = useState(false);
  const busy = useRef(false);
  if (resource.error)
    return (
      <ConnectionScreen
        error={resource.error}
        reload={resource.reload}
        isLoading={resource.isLoading}
      />
    );
  const dashboard = resource.data;
  return (
    <List
      navigationTitle={
        dashboard?.demo?.synthetic ? "Redline Status · DEMO" : "Redline Status"
      }
      isLoading={resource.isLoading || changing}
      isShowingDetail
      searchBarPlaceholder="Find an account…"
    >
      <List.EmptyView
        title="No Provider Accounts"
        description="Connect an account in Redline to see its allowance and scheduler decisions."
        actions={
          <ActionPanel>
            <DashboardAction />
            <RefreshAction reload={resource.reload} />
          </ActionPanel>
        }
      />
      <List.Section
        title={
          dashboard?.scheduler.enabled ? "Dispatch Enabled" : "Dispatch Off"
        }
      >
        {(dashboard?.providers || []).map((provider) => {
          const state = providerState(provider, dashboard!.scheduler.enabled);
          const color =
            state === "RUN"
              ? Color.Green
              : state === "WAIT" || provider.paused
                ? Color.Orange
                : Color.SecondaryText;
          return (
            <List.Item
              key={provider.id}
              id={provider.id}
              title={provider.label || provider.id}
              keywords={[provider.id, provider.provider, state]}
              icon={{ source: Icon.Gauge, tintColor: color }}
              accessories={[{ tag: { value: state, color } }]}
              detail={
                <List.Item.Detail
                  markdown={providerMarkdown(provider, dashboard!)}
                />
              }
              actions={
                <ActionPanel>
                  <DashboardAction />
                  <Action
                    title={
                      provider.paused ? "Resume Provider" : "Pause Provider"
                    }
                    icon={provider.paused ? Icon.Play : Icon.Pause}
                    onAction={async () => {
                      if (busy.current) return;
                      busy.current = true;
                      setChanging(true);
                      try {
                        await getClient().setPaused(
                          provider.id,
                          !provider.paused,
                        );
                        await showToast({
                          style: Toast.Style.Success,
                          title: provider.paused
                            ? "Provider resumed"
                            : "Provider paused",
                          message: provider.id,
                        });
                        await resource.reload();
                      } catch (error) {
                        await reportError(
                          error,
                          "Provider change not confirmed — refresh before retrying",
                        );
                      } finally {
                        busy.current = false;
                        setChanging(false);
                      }
                    }}
                  />
                  <RefreshAction reload={resource.reload} />
                </ActionPanel>
              }
            />
          );
        })}
      </List.Section>
    </List>
  );
}

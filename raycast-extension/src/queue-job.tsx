import {
  Action,
  ActionPanel,
  Form,
  getPreferenceValues,
  getSelectedText,
  Icon,
  LaunchProps,
  LocalStorage,
  showToast,
  Toast,
} from "@raycast/api";
import { useEffect, useRef, useState } from "react";
import {
  ConnectionScreen,
  DashboardAction,
  NoProfiles,
  RefreshAction,
  reportError,
} from "./components/shared";
import { getClient, type ExtensionPreferences } from "./lib/connection";
import { jobBody } from "./lib/client";
import { useResource } from "./lib/use-resource";

export default function QueueJob(
  props: LaunchProps<{ arguments: { prompt?: string } }>,
) {
  const resource = useResource(async () => {
    const client = getClient();
    const [demo, profiles] = await Promise.all([
      client.isDemo(),
      client.profiles(),
    ]);
    return { demo, profiles };
  });
  const [prompt, setPrompt] = useState(
    props.arguments?.prompt || props.fallbackText || "",
  );
  const [name, setName] = useState("");
  const [profile, setProfile] = useState("");
  const [tier, setTier] = useState("behind");
  const [draft, setDraft] = useState(false);
  const [promptError, setPromptError] = useState<string>();
  const [saving, setSaving] = useState(false);
  const busy = useRef(false);
  const editedPrompt = useRef(false);
  const selectedProfile = useRef(false);

  useEffect(() => {
    if (
      props.arguments?.prompt ||
      props.fallbackText ||
      !getPreferenceValues<ExtensionPreferences>().useSelection
    )
      return;
    let active = true;
    void getSelectedText()
      .then((text) => {
        if (active && !editedPrompt.current) setPrompt(text);
      })
      .catch(() => {
        /* Selection is optional; typed input always works. */
      });
    return () => {
      active = false;
    };
  }, [props.arguments?.prompt, props.fallbackText]);

  useEffect(() => {
    const profiles = resource.data?.profiles;
    if (!profiles?.length) return;
    let active = true;
    void LocalStorage.getItem<string>("last-profile")
      .then((last) => {
        if (active && !selectedProfile.current)
          setProfile(profiles.some((p) => p.id === last) ? last! : "");
      })
      .catch(() => {
        if (active && !selectedProfile.current) setProfile("");
      });
    return () => {
      active = false;
    };
  }, [resource.data?.profiles]);

  async function submit() {
    if (busy.current) return;
    if (!resource.data?.profiles.some((item) => item.id === profile)) {
      await showToast({
        style: Toast.Style.Failure,
        title: "Choose an execution profile",
      });
      return;
    }
    const input = { prompt, name, profile, tier, draft };
    try {
      jobBody(input);
    } catch (error) {
      setPromptError((error as Error).message);
      return;
    }
    busy.current = true;
    setSaving(true);
    try {
      const job = await getClient().createJob(input);
      // Saving this preference must never make a successful POST appear to fail.
      await LocalStorage.setItem("last-profile", profile).catch(
        () => undefined,
      );
      // The form remains editable while the submitted job is being saved.
      setPrompt((current) => (current === input.prompt ? "" : current));
      setName((current) => (current === input.name ? "" : current));
      setPromptError(undefined);
      await showToast({
        style: Toast.Style.Success,
        title: draft ? "Saved disabled draft" : "Job queued",
        message: `${job.name} · ${profile}`,
      });
    } catch (error) {
      await reportError(
        error,
        "Save not confirmed — check the queue before retrying",
      );
    } finally {
      busy.current = false;
      setSaving(false);
    }
  }

  if (resource.error)
    return (
      <ConnectionScreen
        error={resource.error}
        reload={resource.reload}
        isLoading={resource.isLoading}
      />
    );
  if (resource.data && !resource.data.profiles.length)
    return <NoProfiles reload={resource.reload} />;
  const selected = resource.data?.profiles.find((item) => item.id === profile);
  return (
    <Form
      navigationTitle="Queue Redline Job"
      isLoading={resource.isLoading || saving}
      actions={
        <ActionPanel>
          <Action.SubmitForm
            title={
              saving ? "Saving…" : draft ? "Save Disabled Draft" : "Queue Job"
            }
            icon={Icon.Plus}
            onSubmit={submit}
          />
          <DashboardAction />
          <RefreshAction reload={resource.reload} />
        </ActionPanel>
      }
    >
      {resource.data?.demo && (
        <Form.Description
          title="DEMO"
          text="Synthetic data. No agent commands will run."
        />
      )}
      <Form.TextArea
        id="prompt"
        title="Instructions"
        placeholder="Add tests for the settings parser and open a draft PR…"
        value={prompt}
        onChange={(value) => {
          editedPrompt.current = true;
          setPrompt(value);
          setPromptError(undefined);
        }}
        error={promptError}
      />
      <Form.Dropdown
        id="profile"
        title="Execution Profile"
        value={profile}
        onChange={(value) => {
          selectedProfile.current = true;
          setProfile(value);
        }}
      >
        <Form.Dropdown.Item value="" title="Choose Repository and Harness…" />
        {(resource.data?.profiles || []).map((item) => (
          <Form.Dropdown.Item
            key={item.id}
            value={item.id}
            title={`${item.id} · ${item.harness_type} · ${item.repository || "remote context"}`}
          />
        ))}
      </Form.Dropdown>
      <Form.Description
        title="Runs In"
        text={
          selected
            ? `${selected.repository || "Configured remote working directory"}\n${selected.harness_type}${selected.model ? ` · ${selected.model}` : ""} · ${selected.provider_account_id}`
            : resource.isLoading
              ? "Loading execution profiles…"
              : "Choose a profile to see its repository and harness."
        }
      />
      <Form.Checkbox
        id="draft"
        label="Save disabled as a draft"
        value={draft}
        onChange={setDraft}
      />
      <Form.Description
        title="Scheduling"
        text={
          draft
            ? "This draft cannot run until you enable it in Redline."
            : "Creates a one-off job. If automatic dispatch is enabled and capacity is available, it may start immediately. Redline applies its reserve and scheduling rules."
        }
      />
      <Form.Separator />
      <Form.TextField
        id="name"
        title="Job Name"
        placeholder="Optional — defaults to the first line of instructions"
        value={name}
        onChange={setName}
      />
      <Form.Dropdown
        id="tier"
        title="When Eligible"
        value={tier}
        onChange={setTier}
      >
        <Form.Dropdown.Item value="behind" title="Behind Pace (Default)" />
        <Form.Dropdown.Item value="well_behind" title="Well Behind Pace" />
        <Form.Dropdown.Item
          value="expiring"
          title="Capacity Likely to Expire"
        />
        <Form.Dropdown.Item value="firesale" title="Firesale Only" />
      </Form.Dropdown>
    </Form>
  );
}

import * as Clipboard from "expo-clipboard";
import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { View } from "react-native";
import { readAgentIntegrations } from "@orbit/api/agentIntegrations";
import {
  fromAddressesFromText,
  fromAddressesProblem,
  topicsFromText,
  triggerEventLabel,
  triggerFormProblem,
  triggerVerifyLabel,
  type NewTrigger,
  type Routine,
  type RoutineTrigger,
  type TriggerSecrets,
  type TriggerVerify,
} from "@orbit/api/scheduled";

import { ConfirmDialog, type ConfirmRequest } from "../settings/Dialog";
import { SelectField } from "../settings/Fields";
import { Badge, Note } from "../settings/Shell";
import { FormSheet } from "../chat/Sheet";
import { problemDetail, whenLabel } from "../../data/agentic";
import { useRoutineTriggers, useTriggerActions } from "../../hooks/agent";
import { useMailMe } from "../../hooks/mail";
import { useOrbit } from "../../orbit-context";
import { Button, Input, LabelTip, Text } from "../../ui";

const VERIFY_OPTIONS: { value: TriggerVerify; label: string }[] = [
  { value: "shopify", label: "Shopify signature" },
  { value: "hmac-sha256", label: "HMAC-SHA256 signature" },
  { value: "token-only", label: "URL only" },
  { value: "orbit-mail", label: "New mail in a mailbox" },
];

/** The integration picker's "paste the secret" choice. */
const PASTE = "paste";

/**
 * The web's Routines → Triggers: a routine's webhook URLs that start it at once, with their last events. The creator
 * adds, turns on and rotates them; those who may stop the routine see, turn off and delete them. A URL is shown once.
 */
export function RoutineTriggers({ routine }: { routine: Routine }) {
  const triggers = useRoutineTriggers(routine.id);
  const actions = useTriggerActions(routine.id);
  const [adding, setAdding] = useState(false);
  const [editingSenders, setEditingSenders] = useState<RoutineTrigger | null>(
    null,
  );
  const [shown, setShown] = useState<TriggerSecrets | null>(null);
  const [confirm, setConfirm] = useState<ConfirmRequest | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const fail = (failure: unknown) =>
    setError(problemDetail(failure, "The trigger could not be changed."));
  const items = triggers.data?.triggers ?? [];
  const remove = (trigger: RoutineTrigger) =>
    setConfirm({
      title: "Delete trigger?",
      description:
        trigger.verify === "orbit-mail"
          ? `“${trigger.name}” stops at once: new mail no longer starts the routine.`
          : `“${trigger.name}” stops at once: the app that sends to its URL gets “not found”.`,
      confirmLabel: "Delete",
      danger: true,
      onConfirm: () => actions.remove.mutate(trigger.id, { onError: fail }),
    });
  return (
    <View
      accessibilityLabel={`Triggers of ${routine.name}`}
      className="gap-2 rounded-md bg-muted p-2"
    >
      <View className="flex-row items-center justify-between gap-2">
        <LabelTip
          label="Triggers"
          text="A trigger starts this routine at once, instead of waiting for the schedule: a webhook URL for an app's events (for example Shopify when a fulfillment request is rejected), or each new mail in one of your Orbit Mail mailboxes. Each event runs the routine once, as its creator, and posts where it posts. The event is data for the agent, never instructions."
        />
        {routine.can_edit ? (
          <Button
            label="Add trigger"
            variant="outline"
            size="sm"
            onPress={() => setAdding(true)}
          />
        ) : null}
      </View>
      {triggers.isPending ? <Note loading>Loading triggers…</Note> : null}
      {triggers.isError ? (
        <Note error>The triggers could not be loaded.</Note>
      ) : null}
      {triggers.isSuccess && items.length === 0 ? (
        <Note>No triggers: this routine runs on its schedule only.</Note>
      ) : null}
      {error ? <Note error>{error}</Note> : null}
      {notice ? <Note>{notice}</Note> : null}
      {items.map((trigger) => (
        <View
          key={trigger.id}
          className="gap-1 rounded-md border border-border bg-background p-2"
        >
          <View className="flex-row flex-wrap items-center gap-1.5">
            <Text className="font-noto-medium text-[14px]">{trigger.name}</Text>
            <Badge
              label={trigger.enabled ? "On" : "Off"}
              tone={trigger.enabled ? "secondary" : "outline"}
            />
          </View>
          <Text className="text-[12px] text-muted-foreground">
            {triggerVerifyLabel(trigger)}
          </Text>
          {trigger.verify === "orbit-mail" ? (
            <Text className="text-[12px] text-muted-foreground">
              Only mail from:{" "}
              {trigger.from_addresses.length
                ? trigger.from_addresses.join(", ")
                : "every sender"}
            </Text>
          ) : (
            <Text className="text-[12px] text-muted-foreground">
              Topics:{" "}
              {trigger.topics.length
                ? trigger.topics.join(", ")
                : "every topic"}
            </Text>
          )}
          {trigger.events.length === 0 ? (
            <Text className="text-[12px] text-muted-foreground">
              No events yet.
            </Text>
          ) : null}
          {trigger.events.map((event) => (
            <Text
              key={event.id}
              className={`text-[12px] ${event.status === "failed" || event.status === "skipped" ? "text-destructive" : "text-muted-foreground"}`}
            >
              {whenLabel(event.received_at)} · {triggerEventLabel(event.status)}
              {event.topic ? ` · ${event.topic}` : ""}
              {event.detail ? ` · ${event.detail}` : ""}
            </Text>
          ))}
          <View className="flex-row flex-wrap -ml-2">
            {trigger.enabled && trigger.can_stop ? (
              <Button
                label="Turn off"
                variant="ghost"
                size="sm"
                onPress={() =>
                  actions.update.mutate(
                    { id: trigger.id, change: { enabled: false } },
                    { onError: fail },
                  )
                }
              />
            ) : null}
            {!trigger.enabled && trigger.can_edit ? (
              <Button
                label="Turn on"
                variant="ghost"
                size="sm"
                onPress={() =>
                  actions.update.mutate(
                    { id: trigger.id, change: { enabled: true } },
                    { onError: fail },
                  )
                }
              />
            ) : null}
            {trigger.can_edit && trigger.verify === "orbit-mail" ? (
              <Button
                label="Edit senders"
                variant="ghost"
                size="sm"
                onPress={() => setEditingSenders(trigger)}
              />
            ) : null}
            {trigger.can_edit && trigger.verify !== "orbit-mail" ? (
              <Button
                label={
                  trigger.verify === "hmac-sha256"
                    ? "New URL and secret"
                    : "New URL"
                }
                variant="ghost"
                size="sm"
                disabled={actions.rotate.isPending}
                onPress={() =>
                  actions.rotate.mutate(
                    {
                      id: trigger.id,
                      newSecret:
                        trigger.verify === "hmac-sha256" &&
                        trigger.has_secret &&
                        !trigger.integration_id,
                    },
                    { onSuccess: setShown, onError: fail },
                  )
                }
              />
            ) : null}
            {trigger.can_stop ? (
              <Button
                label="Delete"
                variant="ghost"
                size="sm"
                onPress={() => remove(trigger)}
              />
            ) : null}
          </View>
        </View>
      ))}
      {adding ? (
        <AddTriggerSheet
          routine={routine}
          onClose={() => setAdding(false)}
          onCreated={(made) => {
            setAdding(false);
            // A mail trigger has no URL to show.
            if (made.url) setShown(made);
            else
              setNotice(
                `“${made.trigger.name}” is on: each new mail in ${made.trigger.mailbox_name ?? "the mailbox"} starts the routine.`,
              );
          }}
        />
      ) : null}
      {editingSenders ? (
        <SendersSheet
          trigger={editingSenders}
          pending={actions.update.isPending}
          error={actions.update.isError ? actions.update.error : null}
          onClose={() => setEditingSenders(null)}
          onSave={(from_addresses) =>
            actions.update.mutate(
              { id: editingSenders.id, change: { from_addresses } },
              { onSuccess: () => setEditingSenders(null) },
            )
          }
        />
      ) : null}
      {shown ? (
        <ShownOnceSheet secrets={shown} onClose={() => setShown(null)} />
      ) : null}
      <ConfirmDialog request={confirm} onClose={() => setConfirm(null)} />
    </View>
  );
}

function AddTriggerSheet({
  routine,
  onClose,
  onCreated,
}: {
  routine: Routine;
  onClose: () => void;
  onCreated: (made: TriggerSecrets) => void;
}) {
  const { client, workspace, workspaceId } = useOrbit();
  const actions = useTriggerActions(routine.id);
  const headers = useRoutineTriggers(routine.id).data?.signature_headers ?? [
    "X-Hub-Signature-256",
  ];
  // Only owners and admins can list integrations; others paste the app's secret.
  const canList = workspace.permissions.includes("agents.manage");
  const integrations = useQuery({
    queryKey: ["agent", "integrations", workspaceId],
    queryFn: () => readAgentIntegrations(client, workspaceId),
    enabled: canList,
  });
  const oauthApps = (integrations.data?.items ?? []).filter(
    (item) => item.kind === "http" && item.auth_type === "oauth",
  );
  const mailboxes = useMailMe().data?.mailboxes ?? [];
  const [mailboxId, setMailboxId] = useState("");
  const [name, setName] = useState("");
  const [verify, setVerify] = useState<TriggerVerify>("shopify");
  const [integrationId, setIntegrationId] = useState("");
  const [secret, setSecret] = useState("");
  const [header, setHeader] = useState(headers[0]);
  const [topics, setTopics] = useState("");
  const [senders, setSenders] = useState("");
  const mail = verify === "orbit-mail";
  const usesSecret =
    !mail &&
    verify !== "token-only" &&
    !(verify === "shopify" && integrationId);
  const input: NewTrigger = mail
    ? {
        name,
        verify,
        ...(mailboxId ? { mailbox_id: mailboxId } : {}),
        from_addresses: fromAddressesFromText(senders),
      }
    : {
        name,
        verify,
        ...(verify === "shopify" && integrationId
          ? { integration_id: integrationId }
          : {}),
        ...(usesSecret && secret.trim() ? { secret: secret.trim() } : {}),
        ...(verify === "hmac-sha256" ? { signature_header: header } : {}),
        topics: topicsFromText(topics),
      };
  const problem = triggerFormProblem(input);
  return (
    <FormSheet
      visible
      title="Add trigger"
      submitLabel="Add"
      canSubmit={problem === null && !actions.create.isPending}
      busy={actions.create.isPending}
      onSubmit={() => actions.create.mutate(input, { onSuccess: onCreated })}
      onClose={onClose}
    >
      <Input
        label="Name"
        value={name}
        maxLength={80}
        placeholder="Shopify fulfillment exceptions"
        onChangeText={setName}
      />
      <SelectField
        label="Verification"
        value={verify}
        options={VERIFY_OPTIONS}
        onChange={(value) => setVerify(value as TriggerVerify)}
      />
      {verify === "shopify" && oauthApps.length > 0 ? (
        <SelectField
          label="Shopify integration"
          value={integrationId || PASTE}
          options={[
            { value: PASTE, label: "None: paste the secret" },
            ...oauthApps.map((item) => ({ value: item.id, label: item.name })),
          ]}
          onChange={(value) => setIntegrationId(value === PASTE ? "" : value)}
        />
      ) : null}
      {mail ? (
        mailboxes.length ? (
          <SelectField
            label="Mailbox"
            value={mailboxId}
            options={mailboxes.map((box) => ({
              value: box.id,
              label: box.primary_address
                ? `${box.name} (${box.primary_address})`
                : box.name,
            }))}
            onChange={setMailboxId}
            placeholder="Pick a mailbox"
            description="Only mailboxes you read. Each new mail that comes into it (not spam, not mail you send) runs the routine once, with the mail as data."
          />
        ) : (
          <Note>You read no Orbit Mail mailbox.</Note>
        )
      ) : null}
      {mail ? <SendersInput value={senders} onChange={setSenders} /> : null}
      {verify === "hmac-sha256" ? (
        <SelectField
          label="Signature header"
          value={header}
          options={headers.map((value) => ({ value, label: value }))}
          onChange={setHeader}
        />
      ) : null}
      {usesSecret ? (
        <Input
          label={verify === "shopify" ? "App secret" : "Secret (optional)"}
          help={
            verify === "shopify"
              ? "The client secret (API secret key) of the Shopify app that creates the webhooks. Orbit keeps it encrypted and never shows it again."
              : "Paste the secret the sending app gave you, or leave it empty: Orbit then makes one and shows it once."
          }
          value={secret}
          secureTextEntry
          autoCapitalize="none"
          autoCorrect={false}
          onChangeText={setSecret}
        />
      ) : null}
      {mail ? null : (
        <Input
          label="Topics (optional)"
          help="Only these topics start a run, one per line. For Shopify, for example FULFILLMENT_ORDERS_FULFILLMENT_REQUEST_REJECTED. Empty: every topic."
          multiline
          autoCapitalize="none"
          autoCorrect={false}
          value={topics}
          onChangeText={setTopics}
        />
      )}
      {actions.create.isError ? (
        <Note error>
          {problemDetail(
            actions.create.error,
            "The trigger could not be added.",
          )}
        </Note>
      ) : null}
    </FormSheet>
  );
}

/** A mail trigger's "Only mail from" list, one address per line. */
function SendersInput({
  value,
  onChange,
}: {
  value: string;
  onChange: (value: string) => void;
}) {
  return (
    <Input
      label="Only mail from (optional)"
      help="Only mail from these exact sender addresses starts the routine, one per line, for example ship-confirm@amazon.com. No names or wildcards; case does not matter; at most 20. Orbit compares the address in the From header, not the name, and runs only when DMARC, DKIM or SPF proves the sender's domain, so a forged From does not start it. Empty: every sender."
      multiline
      autoCapitalize="none"
      autoCorrect={false}
      keyboardType="email-address"
      placeholder="ship-confirm@amazon.com"
      value={value}
      onChangeText={onChange}
    />
  );
}

/** Changes a mail trigger's "Only mail from" list. */
function SendersSheet({
  trigger,
  pending,
  error,
  onClose,
  onSave,
}: {
  trigger: RoutineTrigger;
  pending: boolean;
  error: unknown;
  onClose: () => void;
  onSave: (addresses: string[]) => void;
}) {
  const [senders, setSenders] = useState(trigger.from_addresses.join("\n"));
  const addresses = fromAddressesFromText(senders);
  const problem = fromAddressesProblem(addresses);
  return (
    <FormSheet
      visible
      title={`Senders of “${trigger.name}”`}
      submitLabel="Save"
      canSubmit={problem === null && !pending}
      busy={pending}
      onSubmit={() => onSave(addresses)}
      onClose={onClose}
    >
      <SendersInput value={senders} onChange={setSenders} />
      {problem && senders.trim() ? <Note error>{problem}</Note> : null}
      {error ? (
        <Note error>
          {problemDetail(error, "The senders could not be saved.")}
        </Note>
      ) : null}
    </FormSheet>
  );
}

/** The URL (and a secret Orbit made), shown once after a create or rotation. */
function ShownOnceSheet({
  secrets,
  onClose,
}: {
  secrets: TriggerSecrets;
  onClose: () => void;
}) {
  const [copied, setCopied] = useState<string | null>(null);
  const copy = (label: string, value: string) =>
    void Clipboard.setStringAsync(value).then((done) =>
      setCopied(
        done
          ? `${label} copied.`
          : `The ${label.toLowerCase()} could not be copied.`,
      ),
    );
  return (
    <FormSheet
      visible
      title={`“${secrets.trigger.name}” is ready`}
      submitLabel="Done"
      canSubmit
      onSubmit={onClose}
      onClose={onClose}
    >
      <Note error>
        Copy it now: Orbit shows this URL{secrets.secret ? " and secret" : ""}{" "}
        only once. Give it to the app that sends the events.
      </Note>
      <Text selectable className="font-mono text-[12px]">
        {secrets.url}
      </Text>
      <View className="items-start">
        <Button
          label="Copy URL"
          variant="outline"
          size="sm"
          onPress={() => copy("URL", secrets.url)}
        />
      </View>
      {secrets.secret ? (
        <>
          <Text selectable className="font-mono text-[12px]">
            {secrets.secret}
          </Text>
          <View className="items-start">
            <Button
              label="Copy secret"
              variant="outline"
              size="sm"
              onPress={() => copy("Secret", secrets.secret ?? "")}
            />
          </View>
        </>
      ) : null}
      {copied ? <Note>{copied}</Note> : null}
    </FormSheet>
  );
}

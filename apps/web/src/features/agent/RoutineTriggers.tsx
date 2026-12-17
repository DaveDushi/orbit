import { useState } from "react";
import { toast } from "sonner";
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
import { ConfirmDeleteModal } from "@/components/common/ConfirmDeleteModal";
import { InfoTip } from "@/components/common/InfoTip";
import { Modal } from "@/components/common/Modal";
import { TitleTip } from "@/components/common/TitleTip";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { DialogClose, DialogFooter } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";
import { useCan } from "@/features/workspaces/permissions";
import { useAgentIntegrations } from "@/features/agentIntegrations/api";
import { useMailMe } from "@/features/mail/api/queries";
import {
  useRoutineTriggers,
  useTriggerActions,
} from "@/features/scheduled/api";
import { problemDetail } from "@/features/scheduled/problem";
import { whenLabel } from "@/features/scheduled/times";
import { useWorkspace } from "@/features/workspaces/workspaceContext";

/** The integration picker's "paste the secret" choice. */
const PASTE = "paste";

const VERIFY_LABEL: Record<TriggerVerify, string> = {
  shopify: "Shopify signature",
  "hmac-sha256": "HMAC-SHA256 signature",
  "token-only": "URL only",
  "orbit-mail": "New mail in a mailbox",
};

/**
 * A routine's event triggers: webhook URLs that start a run at once, with the event as data. The creator adds, turns
 * on and rotates them; those who may stop the routine see, turn off and delete them. A URL is shown once.
 */
export function RoutineTriggers({ routine }: { routine: Routine }) {
  const { workspace } = useWorkspace();
  const triggers = useRoutineTriggers(workspace.id, routine.id);
  const actions = useTriggerActions(workspace.id, routine.id);
  const [adding, setAdding] = useState(false);
  const [shown, setShown] = useState<TriggerSecrets | null>(null);
  const [deleting, setDeleting] = useState<RoutineTrigger | null>(null);
  const [editingSenders, setEditingSenders] = useState<RoutineTrigger | null>(
    null,
  );
  const fail = (error: unknown) =>
    toast.error(problemDetail(error, "The trigger could not be changed."));
  const items = triggers.data?.triggers ?? [];
  return (
    <section
      data-slot="routine-triggers"
      aria-label={`Triggers of ${routine.name}`}
      className="flex flex-col gap-2 rounded-md bg-muted/40 p-2 text-xs"
    >
      <div className="flex items-center gap-2">
        <TitleTip
          as="h4"
          title="Triggers"
          className="text-xs font-medium"
          text="A trigger starts this routine at once, instead of waiting for the schedule: a webhook URL for an app's events (for example Shopify when a fulfillment request is rejected), or each new mail in one of your Orbit Mail mailboxes. Each event runs the routine once, as its creator, and posts where it posts. The event is data for the agent, never instructions."
        />
        {routine.can_edit ? (
          <Button
            type="button"
            size="sm"
            variant="outline"
            className="ml-auto"
            onClick={() => setAdding(true)}
          >
            Add trigger
          </Button>
        ) : null}
      </div>
      {triggers.isPending ? null : triggers.isError ? (
        <p role="alert" className="text-destructive">
          The triggers could not be loaded.
        </p>
      ) : items.length === 0 ? (
        <p className="text-muted-foreground">
          No triggers: this routine runs on its schedule only.
        </p>
      ) : (
        <ul className="flex flex-col gap-2">
          {items.map((trigger) => (
            <li
              key={trigger.id}
              data-slot="trigger"
              className="flex flex-col gap-1 rounded-md border border-border bg-background p-2"
            >
              <div className="flex flex-wrap items-center gap-2">
                <span className="text-sm font-medium text-foreground">
                  {trigger.name}
                </span>
                <Badge variant={trigger.enabled ? "secondary" : "outline"}>
                  {trigger.enabled ? "On" : "Off"}
                </Badge>
                <span className="text-muted-foreground">
                  {triggerVerifyLabel(trigger)}
                </span>
              </div>
              {trigger.verify === "orbit-mail" ? (
                <p className="text-muted-foreground">
                  Only mail from:{" "}
                  {trigger.from_addresses.length
                    ? trigger.from_addresses.map((address) => (
                        <code
                          key={address}
                          className="mr-1 font-mono text-foreground"
                        >
                          {address}
                        </code>
                      ))
                    : "every sender"}
                </p>
              ) : (
                <p className="text-muted-foreground">
                  Topics:{" "}
                  {trigger.topics.length
                    ? trigger.topics.map((topic) => (
                        <code
                          key={topic}
                          className="mr-1 font-mono text-foreground"
                        >
                          {topic}
                        </code>
                      ))
                    : "every topic"}
                </p>
              )}
              {trigger.events.length ? (
                <ul aria-label="Last events" className="flex flex-col gap-0.5">
                  {trigger.events.map((event) => (
                    <li key={event.id} className="flex flex-wrap gap-x-2">
                      <span className="text-foreground">
                        {whenLabel(event.received_at)}
                      </span>
                      <span
                        className={
                          event.status === "failed" ||
                          event.status === "skipped"
                            ? "text-destructive"
                            : "text-muted-foreground"
                        }
                      >
                        {triggerEventLabel(event.status)}
                      </span>
                      {event.topic ? (
                        <code className="font-mono text-muted-foreground">
                          {event.topic}
                        </code>
                      ) : null}
                      {event.detail ? (
                        <span className="text-muted-foreground">
                          {event.detail}
                        </span>
                      ) : null}
                    </li>
                  ))}
                </ul>
              ) : (
                <p className="text-muted-foreground">No events yet.</p>
              )}
              <div className="flex flex-wrap gap-1">
                {trigger.enabled ? (
                  trigger.can_stop ? (
                    <Button
                      type="button"
                      size="sm"
                      variant="ghost"
                      onClick={() =>
                        actions.update.mutate(
                          { id: trigger.id, change: { enabled: false } },
                          { onError: fail },
                        )
                      }
                    >
                      Turn off
                    </Button>
                  ) : null
                ) : trigger.can_edit ? (
                  <Button
                    type="button"
                    size="sm"
                    variant="ghost"
                    onClick={() =>
                      actions.update.mutate(
                        { id: trigger.id, change: { enabled: true } },
                        { onError: fail },
                      )
                    }
                  >
                    Turn on
                  </Button>
                ) : null}
                {trigger.can_edit && trigger.verify === "orbit-mail" ? (
                  <Button
                    type="button"
                    size="sm"
                    variant="ghost"
                    onClick={() => setEditingSenders(trigger)}
                  >
                    Edit senders
                  </Button>
                ) : null}
                {trigger.can_edit && trigger.verify !== "orbit-mail" ? (
                  <Button
                    type="button"
                    size="sm"
                    variant="ghost"
                    disabled={actions.rotate.isPending}
                    onClick={() =>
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
                  >
                    {trigger.verify === "hmac-sha256"
                      ? "New URL and secret"
                      : "New URL"}
                  </Button>
                ) : null}
                {trigger.can_stop ? (
                  <Button
                    type="button"
                    size="sm"
                    variant="ghost"
                    className="text-destructive"
                    onClick={() => setDeleting(trigger)}
                  >
                    Delete
                  </Button>
                ) : null}
              </div>
            </li>
          ))}
        </ul>
      )}
      {adding ? (
        <AddTriggerDialog
          routine={routine}
          onClose={() => setAdding(false)}
          onCreated={(made) => {
            setAdding(false);
            // A mail trigger has no URL to show.
            if (made.url) setShown(made);
            else
              toast.success(
                `“${made.trigger.name}” is on: each new mail in ${made.trigger.mailbox_name ?? "the mailbox"} starts the routine.`,
              );
          }}
        />
      ) : null}
      {editingSenders ? (
        <SendersDialog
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
        <ShownOnceDialog secrets={shown} onClose={() => setShown(null)} />
      ) : null}
      {deleting ? (
        <ConfirmDeleteModal
          title="Delete trigger?"
          description={
            deleting.verify === "orbit-mail"
              ? `“${deleting.name}” stops at once: new mail no longer starts the routine.`
              : `“${deleting.name}” stops at once: the app that sends to its URL gets “not found”.`
          }
          onClose={() => setDeleting(null)}
          onConfirm={() =>
            actions.remove.mutate(deleting.id, {
              onSuccess: () => setDeleting(null),
              onError: fail,
            })
          }
        />
      ) : null}
    </section>
  );
}

function AddTriggerDialog({
  routine,
  onClose,
  onCreated,
}: {
  routine: Routine;
  onClose: () => void;
  onCreated: (made: TriggerSecrets) => void;
}) {
  const { workspace } = useWorkspace();
  const actions = useTriggerActions(workspace.id, routine.id);
  const headers = useRoutineTriggers(workspace.id, routine.id).data
    ?.signature_headers ?? ["X-Hub-Signature-256"];
  // Only owners and admins can list integrations; others paste the app's secret.
  const integrations = useAgentIntegrations(
    workspace.id,
    useCan("agents.manage"),
  );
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
        ...(verify !== "token-only" &&
        !(verify === "shopify" && integrationId) &&
        secret.trim()
          ? { secret: secret.trim() }
          : {}),
        ...(verify === "hmac-sha256" ? { signature_header: header } : {}),
        topics: topicsFromText(topics),
      };
  const problem = triggerFormProblem(input);
  return (
    <Modal
      title={`Add a trigger to “${routine.name}”`}
      onClose={onClose}
      className="sm:max-w-lg"
    >
      <form
        className="flex flex-col gap-3 text-sm"
        onSubmit={(event) => {
          event.preventDefault();
          if (!problem) actions.create.mutate(input, { onSuccess: onCreated });
        }}
      >
        <label className="flex flex-col gap-1">
          <span className="font-medium">Name</span>
          <Input
            value={name}
            maxLength={80}
            placeholder="Shopify fulfillment exceptions"
            onChange={(event) => setName(event.target.value)}
          />
        </label>
        <label className="flex flex-col gap-1">
          <span className="flex items-center gap-1 font-medium">
            Verification{" "}
            <InfoTip text="How Orbit checks that an event really comes from the app. Shopify signs each webhook with its app's secret; other apps can sign with a shared HMAC-SHA256 secret. “URL only” trusts anyone who has the URL. “New mail in a mailbox” needs no URL: each new mail in one of your mailboxes starts the routine." />
          </span>
          <Select
            value={verify}
            onValueChange={(value) => setVerify(value as TriggerVerify)}
          >
            <SelectTrigger aria-label="Verification">
              <SelectValue>{VERIFY_LABEL[verify]}</SelectValue>
            </SelectTrigger>
            <SelectContent>
              {(Object.keys(VERIFY_LABEL) as TriggerVerify[]).map((value) => (
                <SelectItem key={value} value={value}>
                  {VERIFY_LABEL[value]}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </label>
        {verify === "shopify" && oauthApps.length > 0 ? (
          <label className="flex flex-col gap-1">
            <span className="flex items-center gap-1 font-medium">
              Shopify integration{" "}
              <InfoTip text="Orbit checks Shopify's signature with the client secret of this integration's app: the app that creates the webhook subscription. Pick none to paste the secret instead." />
            </span>
            <Select
              value={integrationId || PASTE}
              onValueChange={(value) =>
                setIntegrationId(value === PASTE ? "" : String(value))
              }
            >
              <SelectTrigger aria-label="Shopify integration">
                <SelectValue>
                  {oauthApps.find((item) => item.id === integrationId)?.name ??
                    "None: paste the secret"}
                </SelectValue>
              </SelectTrigger>
              <SelectContent>
                <SelectItem value={PASTE}>None: paste the secret</SelectItem>
                {oauthApps.map((item) => (
                  <SelectItem key={item.id} value={item.id}>
                    {item.name}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </label>
        ) : null}
        {verify === "hmac-sha256" ? (
          <label className="flex flex-col gap-1">
            <span className="font-medium">Signature header</span>
            <Select
              value={header}
              onValueChange={(value) => setHeader(String(value))}
            >
              <SelectTrigger aria-label="Signature header">
                <SelectValue>{header}</SelectValue>
              </SelectTrigger>
              <SelectContent>
                {headers.map((value) => (
                  <SelectItem key={value} value={value}>
                    {value}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </label>
        ) : null}
        {mail ? (
          <label className="flex flex-col gap-1">
            <span className="flex items-center gap-1 font-medium">
              Mailbox{" "}
              <InfoTip text="Only mailboxes you read. Each new mail that comes into it (not spam, not mail you send) runs the routine once, with the mail as data. If you stop reading the mailbox, its mail no longer runs the routine." />
            </span>
            {mailboxes.length ? (
              <Select
                value={mailboxId}
                onValueChange={(value) => setMailboxId(String(value))}
              >
                <SelectTrigger aria-label="Mailbox">
                  <SelectValue>
                    {mailboxes.find((box) => box.id === mailboxId)?.name ??
                      "Pick a mailbox"}
                  </SelectValue>
                </SelectTrigger>
                <SelectContent>
                  {mailboxes.map((box) => (
                    <SelectItem key={box.id} value={box.id}>
                      {box.primary_address
                        ? `${box.name} (${box.primary_address})`
                        : box.name}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            ) : (
              <p className="text-muted-foreground">
                You read no Orbit Mail mailbox.
              </p>
            )}
          </label>
        ) : null}
        {mail ? <SendersField value={senders} onChange={setSenders} /> : null}
        {!mail &&
        verify !== "token-only" &&
        !(verify === "shopify" && integrationId) ? (
          <label className="flex flex-col gap-1">
            <span className="flex items-center gap-1 font-medium">
              {verify === "shopify" ? "App secret" : "Secret (optional)"}{" "}
              <InfoTip
                text={
                  verify === "shopify"
                    ? "The client secret (API secret key) of the Shopify app that creates the webhooks. Orbit keeps it encrypted and never shows it again."
                    : "Paste the secret the sending app gave you, or leave it empty: Orbit then makes one and shows it once."
                }
              />
            </span>
            <Input
              type="password"
              autoComplete="off"
              value={secret}
              onChange={(event) => setSecret(event.target.value)}
            />
          </label>
        ) : null}
        {mail ? null : (
          <label className="flex flex-col gap-1">
            <span className="flex items-center gap-1 font-medium">
              Topics (optional){" "}
              <InfoTip text="Only these topics start a run, one per line. For Shopify, for example FULFILLMENT_ORDERS_FULFILLMENT_REQUEST_REJECTED or fulfillment_orders/fulfillment_request_rejected. Empty: every topic." />
            </span>
            <Textarea
              rows={3}
              value={topics}
              onChange={(event) => setTopics(event.target.value)}
            />
          </label>
        )}
        {actions.create.isError ? (
          <p role="alert" className="text-destructive">
            {problemDetail(
              actions.create.error,
              "The trigger could not be added.",
            )}
          </p>
        ) : null}
        <DialogFooter>
          <DialogClose render={<Button type="button" variant="outline" />}>
            Cancel
          </DialogClose>
          <Button
            type="submit"
            disabled={problem !== null || actions.create.isPending}
            title={problem ?? undefined}
          >
            Add trigger
          </Button>
        </DialogFooter>
      </form>
    </Modal>
  );
}

/** A mail trigger's "Only mail from" list, one address per line. */
function SendersField({
  value,
  onChange,
}: {
  value: string;
  onChange: (value: string) => void;
}) {
  return (
    <label className="flex flex-col gap-1">
      <span className="flex items-center gap-1 font-medium">
        Only mail from (optional){" "}
        <InfoTip text="Only mail from these exact sender addresses starts the routine, one per line, for example ship-confirm@amazon.com. No names or wildcards; case does not matter; at most 20. Orbit compares the address in the From header, not the name, and runs only when DMARC, DKIM or SPF proves the sender's domain, so a forged From does not start it. Empty: every sender." />
      </span>
      <Textarea
        rows={3}
        aria-label="Only mail from"
        placeholder="ship-confirm@amazon.com"
        value={value}
        onChange={(event) => onChange(event.target.value)}
      />
    </label>
  );
}

/** Changes a mail trigger's "Only mail from" list. */
function SendersDialog({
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
    <Modal
      title={`Senders of “${trigger.name}”`}
      onClose={onClose}
      className="sm:max-w-lg"
    >
      <form
        className="flex flex-col gap-3 text-sm"
        onSubmit={(event) => {
          event.preventDefault();
          if (!problem) onSave(addresses);
        }}
      >
        <SendersField value={senders} onChange={setSenders} />
        {problem && senders.trim() ? (
          <p role="alert" className="text-destructive">
            {problem}
          </p>
        ) : null}
        {error ? (
          <p role="alert" className="text-destructive">
            {problemDetail(error, "The senders could not be saved.")}
          </p>
        ) : null}
        <DialogFooter>
          <DialogClose render={<Button type="button" variant="outline" />}>
            Cancel
          </DialogClose>
          <Button type="submit" disabled={problem !== null || pending}>
            Save
          </Button>
        </DialogFooter>
      </form>
    </Modal>
  );
}

/** The URL (and a secret Orbit made), shown once after a create or rotation. */
function ShownOnceDialog({
  secrets,
  onClose,
}: {
  secrets: TriggerSecrets;
  onClose: () => void;
}) {
  const copy = (label: string, value: string) =>
    void navigator.clipboard.writeText(value).then(
      () => toast.success(`${label} copied.`),
      () =>
        toast.error(
          `The ${label.toLowerCase()} could not be copied: select it and copy it.`,
        ),
    );
  return (
    <Modal
      title={`“${secrets.trigger.name}” is ready`}
      onClose={onClose}
      dismissible={false}
      className="sm:max-w-xl"
    >
      <div className="flex flex-col gap-3 text-sm">
        <p role="status" className="text-destructive">
          Copy it now: Orbit shows this URL{secrets.secret ? " and secret" : ""}{" "}
          only once. Give it to the app that sends the events.
        </p>
        <label className="flex flex-col gap-1">
          <span className="font-medium">Webhook URL (POST)</span>
          <div className="flex gap-2">
            <Input
              readOnly
              value={secrets.url}
              className="font-mono text-xs"
              onFocus={(event) => event.target.select()}
            />
            <Button
              type="button"
              variant="outline"
              onClick={() => copy("URL", secrets.url)}
            >
              Copy
            </Button>
          </div>
        </label>
        {secrets.secret ? (
          <label className="flex flex-col gap-1">
            <span className="font-medium">Signing secret</span>
            <div className="flex gap-2">
              <Input
                readOnly
                value={secrets.secret}
                className="font-mono text-xs"
                onFocus={(event) => event.target.select()}
              />
              <Button
                type="button"
                variant="outline"
                onClick={() => copy("Secret", secrets.secret ?? "")}
              >
                Copy
              </Button>
            </div>
          </label>
        ) : null}
        <DialogFooter>
          <Button type="button" onClick={onClose}>
            Done
          </Button>
        </DialogFooter>
      </div>
    </Modal>
  );
}

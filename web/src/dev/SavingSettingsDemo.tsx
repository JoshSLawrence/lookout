import { useState, type ReactNode } from "react";

import {
  Button,
  Card,
  DaysSetting,
  Field,
  Input,
  LeaveDialog,
  SaveBar,
  Section,
  SettingsForm,
  Switch,
  linkStyles,
  useSettingsForm,
} from "../components/ui";

/** What the demo form saves, in this page only. */
const sampleSaved = { name: "Payments", threshold: "30", thresholdLocked: false, digest: true };

/**
 * A settings form, with one save bar and the question on leaving
 * (direction.md §3, Saving settings): working, and each of the bar's states.
 */
export function SavingSettings() {
  const [saved, setSaved] = useState(sampleSaved);
  const form = useSettingsForm({
    saved,
    parts: [
      {
        name: "sample",
        keys: ["name", "threshold", "thresholdLocked", "digest"],
        save: async (values) => {
          await new Promise((resolve) => setTimeout(resolve, 600));
          setSaved(values);
        },
      },
    ],
    invalid: (values) => !/^\d{1,6}$/.test(values.threshold.trim()),
  });
  const [leaving, setLeaving] = useState(false);
  const [leavingAfterFailure, setLeavingAfterFailure] = useState(false);
  const [leavingWhileSaving, setLeavingWhileSaving] = useState(false);
  const thresholdInvalid = !/^\d{1,6}$/.test(form.values.threshold.trim());
  return (
    <Section
      title="Saving settings"
      description="SettingsForm and SaveBar: change several, then Save them all, or Discard them. The bar is there only while something isn't saved; each changed setting has a dot."
    >
      <div className="grid items-start gap-6 min-[760px]:grid-cols-2">
        <SettingsForm form={form} label="Sample settings">
          <Card title="Working form" description="Change these. Saving takes 600ms.">
            <Field label="Team name" changed={form.isChanged("name")}>
              <Input
                value={form.values.name}
                onChange={(e) => {
                  form.set("name", e.target.value);
                }}
              />
            </Field>
            <div id="gallery-threshold" className="mt-4">
              <DaysSetting
                label="Rotation"
                unit="days before expiry"
                help="A whole number. Type a letter to see Save refuse it."
                value={form.values.threshold}
                changed={form.isChanged("threshold")}
                errors={thresholdInvalid ? ["Enter a whole number of days."] : []}
                onChange={(threshold) => {
                  form.set("threshold", threshold);
                }}
                lock={{
                  locked: form.values.thresholdLocked,
                  label: "Lock the rotation",
                  changed: form.isChanged("thresholdLocked"),
                  onChange: (locked) => {
                    form.set("thresholdLocked", locked);
                  },
                }}
              />
            </div>
            <div className="mt-4">
              <Switch
                label="Team digest"
                checked={form.values.digest}
                changed={form.isChanged("digest")}
                onCheckedChange={(digest) => {
                  form.set("digest", digest);
                }}
              />
            </div>
          </Card>
        </SettingsForm>

        <Card title="Changed settings" description="A dot, and “not saved” after the name.">
          <Field label="Team name" changed>
            <Input defaultValue="Payments platform" />
          </Field>
          <div className="mt-4">
            <DaysSetting
              label="Heads-up email"
              unit="days before expiry"
              help="Changed, and its Lock too."
              value="45"
              changed
              onChange={() => undefined}
              lock={{
                locked: true,
                label: "Lock the Heads-up email",
                changed: true,
                onChange: () => undefined,
              }}
            />
          </div>
          <div className="mt-4 flex flex-wrap gap-4">
            <Switch label="Routine updates" checked changed />
            <Switch label="Needs attention from Payments" labelHidden checked={false} changed />
          </div>
        </Card>
      </div>

      <h3 className="mt-6 text-sm font-semibold">The save bar’s states</h3>
      <p className="mt-1 text-xs text-fg-3">Clean: no bar at all, so nothing is greyed out.</p>
      {/* A form of its own, as the bar's Save is a submit button. */}
      <form
        aria-label="Save bar states"
        className="grid gap-x-6 min-[760px]:grid-cols-2"
        onSubmit={(e) => {
          e.preventDefault();
        }}
      >
        <BarState label="Changed">
          <SaveBar count={3} onDiscard={() => undefined} />
        </BarState>
        <BarState label="Saving">
          <SaveBar count={3} saving onDiscard={() => undefined} />
        </BarState>
        <BarState label="Checking, before anything is sent">
          <SaveBar count={2} saving checking onDiscard={() => undefined} />
        </BarState>
        <BarState label="Saved, for 4 seconds">
          <SaveBar count={0} saved={3} onDiscard={() => undefined} />
        </BarState>
        <BarState label="Saved, with what it did">
          <SaveBar
            count={0}
            saved={2}
            savedNote="3 extra addresses now get nothing until their domains are allowed again."
            onDiscard={() => undefined}
          />
        </BarState>
        <BarState label="Can’t save yet">
          <SaveBar
            count={3}
            problem={{
              tone: "danger",
              title: "1 setting needs fixing before this can save.",
              children: (
                <a href="#gallery-threshold" className={linkStyles}>
                  Rotation
                </a>
              ),
            }}
            onDiscard={() => undefined}
          />
        </BarState>
        <BarState label="Partly saved">
          <SaveBar
            count={1}
            problem={{
              tone: "danger",
              title: "Saved 2 of 3 changes.",
              children: (
                <p>
                  The Orphan handling didn’t save: Lookout couldn’t reach its database. Try again.
                </p>
              ),
            }}
            onDiscard={() => undefined}
          />
        </BarState>
        <BarState label="Nothing saved">
          <SaveBar
            count={3}
            problem={{
              tone: "danger",
              title: "Nothing was saved.",
              children: (
                <>
                  <p>Lookout couldn’t be reached. Check your connection, then save again.</p>
                  <p>Your changes are still here.</p>
                </>
              ),
            }}
            onDiscard={() => undefined}
          />
        </BarState>
        <BarState label="Changed by someone else">
          <SaveBar
            count={2}
            conflict
            problem={{
              tone: "warning",
              title: "Sam Rivera changed the Team defaults at 10:14, after you opened them.",
              children: (
                <p>
                  Your 2 changes weren’t saved. Discard yours to see theirs, then change what you
                  still need.
                </p>
              ),
            }}
            onDiscard={() => undefined}
            onDiscardTheirs={() => undefined}
          />
        </BarState>
        <BarState label="Changed by someone else, to the same">
          <SaveBar
            count={0}
            conflict
            problem={{
              tone: "warning",
              title: "Sam Rivera changed the Team defaults at 10:14, after you opened them.",
              children: <p>What they saved matches your changes, so nothing is left to save.</p>,
            }}
            onDiscard={() => undefined}
            onDiscardTheirs={() => undefined}
          />
        </BarState>
      </form>

      <div className="mt-4">
        <Button
          onClick={() => {
            setLeaving(true);
          }}
        >
          Leave without saving?…
        </Button>
        <LeaveDialog
          open={leaving}
          count={3}
          place="Notifications"
          onDiscard={() => {
            setLeaving(false);
          }}
          onKeep={() => {
            setLeaving(false);
          }}
          onSave={() => {
            setLeaving(false);
          }}
        />{" "}
        <Button
          onClick={() => {
            setLeavingAfterFailure(true);
          }}
        >
          Leave without saving, after a save failed?…
        </Button>
        {/* As over a Save from the bar that failed while it was open. */}
        <LeaveDialog
          open={leavingAfterFailure}
          count={2}
          place="Notifications"
          status={{
            text: "Your email from the Payments Team didn’t save: Lookout couldn’t reach its database. Try again.",
            failed: true,
          }}
          onDiscard={() => {
            setLeavingAfterFailure(false);
          }}
          onKeep={() => {
            setLeavingAfterFailure(false);
          }}
          onSave={() => {
            setLeavingAfterFailure(false);
          }}
        />{" "}
        <Button
          onClick={() => {
            setLeavingWhileSaving(true);
          }}
        >
          Leave without saving, while a save runs?…
        </Button>
        {/* As over a Save from the bar, while it saves. */}
        <LeaveDialog
          open={leavingWhileSaving}
          count={2}
          place="Notifications"
          busy
          status={{ text: "Saving your change…", failed: false }}
          onDiscard={() => {
            setLeavingWhileSaving(false);
          }}
          onKeep={() => {
            setLeavingWhileSaving(false);
          }}
          onSave={() => {
            setLeavingWhileSaving(false);
          }}
        />
      </div>
    </Section>
  );
}

/** One of the bar's states, in a box of its own, so it stays where it's drawn. */
function BarState({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="mt-3">
      <p className="text-xs text-fg-3">{label}</p>
      {/* The 20px a form puts above its bar. */}
      <div className="mt-5">{children}</div>
    </div>
  );
}

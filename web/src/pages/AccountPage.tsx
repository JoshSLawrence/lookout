import { useQuery } from "@tanstack/react-query";
import type { ReactNode } from "react";

import { meQuery } from "../api/queries";

function Field({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="grid grid-cols-3 gap-4 py-3">
      <dt className="text-sm text-stone-500">{label}</dt>
      <dd className="col-span-2 text-sm break-all text-stone-900">{children}</dd>
    </div>
  );
}

const none = <span className="text-stone-400">None</span>;

/** Who you're signed in as. */
export function AccountPage() {
  const me = useQuery(meQuery);
  if (!me.data) return null;
  const { account, isPlatformOperator } = me.data;

  return (
    <main className="mx-auto max-w-4xl px-6 py-8">
      <h1 className="text-2xl font-semibold tracking-tight text-stone-900">Account</h1>
      <dl className="mt-6 divide-y divide-stone-200 border-y border-stone-200">
        <Field label="Name">{account.displayName}</Field>
        <Field label="Email">{account.email ?? none}</Field>
        <Field label="Username">{account.username ?? none}</Field>
        <Field label="Entra tenant ID">
          <span className="font-mono">{account.entraTenantId}</span>
        </Field>
        <Field label="Object ID">
          <span className="font-mono">{account.entraObjectId}</span>
        </Field>
        <Field label="Last sign-in">
          <time dateTime={account.lastSignInAt}>
            {new Date(account.lastSignInAt).toLocaleString()}
          </time>
        </Field>
        <Field label="Roles">{isPlatformOperator ? "Platform operator" : none}</Field>
      </dl>
    </main>
  );
}

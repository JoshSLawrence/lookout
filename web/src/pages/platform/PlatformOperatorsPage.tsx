import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";

import type { PlatformOperator } from "../../api/client";
import {
  grantPlatformOperator,
  meQuery,
  operatorsQuery,
  revokePlatformOperator,
} from "../../api/queries";
import {
  Button,
  Cell,
  ConfirmButton,
  ErrorAlert,
  Loading,
  Section,
  Table,
  Time,
  inputStyles,
} from "../../components/ui";

/** Who's a Platform operator, and granting and revoking the role. */
export function PlatformOperatorsPage() {
  const me = useQuery(meQuery);
  const operators = useQuery(operatorsQuery);
  const queryClient = useQueryClient();
  const [address, setAddress] = useState("");

  const refresh = () => queryClient.invalidateQueries({ queryKey: ["platform"] });
  const grant = useMutation({
    mutationFn: grantPlatformOperator,
    onSuccess: async () => {
      setAddress("");
      await refresh();
    },
  });
  const revoke = useMutation({ mutationFn: revokePlatformOperator, onSuccess: refresh });

  return (
    <main className="mx-auto max-w-4xl px-6 pb-8">
      <Section
        title="Grant the Platform operator role"
        description="They must have signed in to Lookout at least once."
      >
        <form
          className="flex flex-wrap items-end gap-3"
          onSubmit={(e) => {
            e.preventDefault();
            grant.mutate(address);
          }}
        >
          <label className="flex flex-col gap-1 text-sm text-stone-700">
            Email or username
            <input
              required
              value={address}
              onChange={(e) => {
                setAddress(e.target.value);
              }}
              placeholder="someone@contoso.example"
              className={`${inputStyles} w-80`}
            />
          </label>
          <Button type="submit" variant="primary" disabled={grant.isPending}>
            Grant
          </Button>
        </form>
        <ErrorAlert error={grant.error ?? revoke.error} />
      </Section>

      <Section title="Platform operators">
        {operators.isPending && <Loading />}
        <ErrorAlert error={operators.error} />
        {operators.data && (
          <Table head={["Name", "Role from", ""]}>
            {operators.data.map((op) => (
              <OperatorRow
                key={op.account.id}
                op={op}
                isMe={op.account.id === me.data?.account.id}
                busy={revoke.isPending}
                onRevoke={() => {
                  revoke.mutate(op.account.id);
                }}
              />
            ))}
          </Table>
        )}
      </Section>
    </main>
  );
}

function OperatorRow({
  op,
  isMe,
  busy,
  onRevoke,
}: {
  op: PlatformOperator;
  isMe: boolean;
  busy: boolean;
  onRevoke: () => void;
}) {
  const { account, grant } = op;
  let action;
  if (op.fromConfig) {
    action = (
      <span className="text-xs text-stone-500">
        Set in deployment config. Remove them from LOOKOUT_PLATFORM_OPERATORS to revoke it.
      </span>
    );
  } else if (isMe) {
    action = (
      <span className="text-xs text-stone-500">Another Platform operator can revoke yours.</span>
    );
  } else {
    action = (
      <ConfirmButton
        label="Revoke"
        confirmLabel={`Revoke ${account.displayName}`}
        disabled={busy}
        onConfirm={onRevoke}
      />
    );
  }
  return (
    <tr>
      <Cell>
        <span className="font-medium">{account.displayName}</span>
        <span className="block text-xs text-stone-500">{account.email ?? account.username}</span>
      </Cell>
      <Cell className="text-stone-600">
        {op.fromConfig && <span className="block">Deployment config</span>}
        {grant && (
          <span className="block">
            Granted by {grant.grantedBy.displayName}, <Time at={grant.grantedAt} />
          </span>
        )}
      </Cell>
      <Cell className="max-w-56 text-right">{action}</Cell>
    </tr>
  );
}

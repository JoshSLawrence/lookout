import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ShieldPlus } from "lucide-react";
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
  Card,
  Cell,
  ConfirmDialog,
  ErrorAlert,
  Field,
  Input,
  Pill,
  Section,
  SkeletonRows,
  Table,
  Time,
} from "../../components/ui";

const head = ["Name", "Role from", { label: "Actions", kind: "actions" as const, hidden: true }];

/** Who's a Platform operator, and granting and revoking the role. */
export function PlatformOperatorsPage() {
  const me = useQuery(meQuery);
  const operators = useQuery(operatorsQuery);
  const queryClient = useQueryClient();
  const [upn, setUpn] = useState("");

  const refresh = () => queryClient.invalidateQueries({ queryKey: ["platform"] });
  const grant = useMutation({
    mutationFn: grantPlatformOperator,
    onSuccess: async () => {
      setUpn("");
      await refresh();
    },
  });
  const revoke = useMutation({ mutationFn: revokePlatformOperator, onSuccess: refresh });

  return (
    <div>
      <form
        className="mt-7"
        aria-label="Grant the Platform operator role"
        onSubmit={(e) => {
          e.preventDefault();
          grant.mutate(upn);
        }}
      >
        <Card
          title="Grant the Platform operator role"
          description="They must have signed in to Lookout at least once."
          footer={
            <Button
              type="submit"
              variant="primary"
              icon={ShieldPlus}
              loading={grant.isPending}
              loadingLabel="Granting…"
            >
              Grant
            </Button>
          }
        >
          <Field label="UPN" help="Their user principal name." className="max-w-sm">
            <Input
              required
              value={upn}
              onChange={(e) => {
                setUpn(e.target.value);
              }}
              placeholder="someone@contoso.example"
            />
          </Field>
          <ErrorAlert error={grant.error} />
        </Card>
      </form>

      <Section title="Platform operators">
        <ErrorAlert error={operators.error ?? revoke.error} />
        {operators.isPending && (
          <Table head={head} label="Platform operators">
            <SkeletonRows columns={head.length} />
          </Table>
        )}
        {operators.data && (
          <Table head={head} label="Platform operators">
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
    </div>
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
      <span className="text-xs text-fg-3">
        Set in deployment config. Remove them from LOOKOUT_PLATFORM_OPERATORS to revoke it.
      </span>
    );
  } else if (isMe) {
    action = <span className="text-xs text-fg-3">Another Platform operator can revoke yours.</span>;
  } else {
    action = (
      <ConfirmDialog
        label="Revoke"
        size="sm"
        confirmLabel={`Revoke ${account.displayName}`}
        description={`${account.displayName} stops being a Platform operator. They keep their Organizations.`}
        disabled={busy}
        onConfirm={onRevoke}
      />
    );
  }
  return (
    <tr>
      <Cell>
        <span className="font-medium">{account.displayName}</span>
        <span className="block text-xs text-fg-3">{account.email ?? account.username}</span>
      </Cell>
      <Cell className="text-fg-2">
        {op.fromConfig && (
          <span className="block">
            <Pill tone="info">Deployment config</Pill>
          </span>
        )}
        {grant && (
          <span className="block">
            Granted by {grant.grantedBy.displayName}, <Time at={grant.grantedAt} />
          </span>
        )}
      </Cell>
      <Cell className="max-w-64 text-right whitespace-normal">{action}</Cell>
    </tr>
  );
}

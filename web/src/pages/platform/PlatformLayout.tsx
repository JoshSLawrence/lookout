import { useQuery } from "@tanstack/react-query";
import { Link, Outlet } from "@tanstack/react-router";

import { meQuery } from "../../api/queries";
import { Page, pageWidth, tabNavStyles, tabStyles } from "../../components/ui";

const tab = tabStyles;

/** The Platform operator console at /platform. */
export function PlatformLayout() {
  const me = useQuery(meQuery);
  if (!me.data) return null;
  if (!me.data.isPlatformOperator) {
    return (
      <Page title="Operator console">
        <p className="mt-4 text-sm text-stone-600">
          Only Platform operators can use the operator console. Ask a Platform operator to grant you
          the role.
        </p>
      </Page>
    );
  }
  return (
    <div>
      <div className="border-b border-stone-200">
        <div className={`${pageWidth} pt-6`}>
          <h1 className="text-2xl font-semibold tracking-tight text-stone-900">Operator console</h1>
          <p className="mt-1 text-sm text-stone-600">
            Platform operators create Organizations and manage who else is a Platform operator.
            Being one gives no access to Organizations you aren’t a member of.
          </p>
          <nav aria-label="Operator console" className={tabNavStyles}>
            <Link to="/platform" activeOptions={{ exact: true }} className={tab}>
              Organizations
            </Link>
            <Link to="/platform/operators" className={tab}>
              Platform operators
            </Link>
            <Link to="/platform/audit" className={tab}>
              Audit log
            </Link>
          </nav>
        </div>
      </div>
      <Outlet />
    </div>
  );
}

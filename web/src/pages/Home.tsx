// SPDX-License-Identifier: AGPL-3.0-only
import { Link } from "react-router";
import { PageHeader, Section } from "../components/ui";
import { useT } from "../i18n";
import { can, useSession } from "../session";

export function HomePage() {
  const t = useT();
  const { session } = useSession();
  const user = session.user;
  const roles = user?.roles ?? [];
  return (
    <>
      <PageHeader
        title={t("home.title", { name: user?.display_name ?? "" })}
        description={t("home.intro")}
      />
      <Section title={t("home.next")}>
        <ul className="flex list-disc flex-col gap-2 pl-6">
          {can(session, "connections.manage") && (
            <li>
              <Link to="/connections" className="text-accent underline">
                {t("home.add_connection")}
              </Link>
            </li>
          )}
          {can(session, "users.manage") && (
            <li>
              <Link to="/users" className="text-accent underline">
                {t("home.invite_users")}
              </Link>
            </li>
          )}
          {user && user.passkeys === 0 && (
            <li>
              <Link to="/account" className="text-accent underline">
                {t("home.add_passkey")}
              </Link>
            </li>
          )}
          {roles.length === 0 && <li>{t("home.no_roles")}</li>}
          <li>{t("home.coming")}</li>
        </ul>
      </Section>
    </>
  );
}

export function NotFoundPage() {
  const t = useT();
  return <PageHeader title={t("notfound.title")} description={t("notfound.intro")} />;
}

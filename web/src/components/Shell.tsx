// SPDX-License-Identifier: AGPL-3.0-only
// The frame around every signed-in page: skip link, header, navigation with
// the connection list, main area and the footer with the source link (AGPL).
import type { ReactNode } from "react";
import { useCallback } from "react";
import { NavLink, useNavigate } from "react-router";
import { api, call, type Connection } from "../api/client";
import { useT } from "../i18n";
import { useLoad } from "../lib/useLoad";
import { can, useSession } from "../session";
import { LanguageSwitch } from "./LanguageSwitch";
import { Badge, Button } from "./ui";

export function EnvironmentBadge({ env }: { env: string }) {
  const t = useT();
  return env === "production" ? (
    <Badge tone="danger">{t("env.production")}</Badge>
  ) : (
    <Badge>{t("env.test")}</Badge>
  );
}

function navClass({ isActive }: { isActive: boolean }) {
  return `block rounded-md px-3 py-2 ${isActive ? "bg-accent-soft font-semibold text-fg" : "text-fg hover:bg-surface"}`;
}

function ConnectionList() {
  const t = useT();
  const fetchList = useCallback(() => call(api.GET("/connections")), []);
  const { data } = useLoad(fetchList);
  const connections: Connection[] = data ?? [];
  if (connections.length === 0) {
    return <p className="px-3 text-sm text-muted">{t("nav.no_connections")}</p>;
  }
  return (
    <ul aria-label={t("nav.connections_tree")} className="flex flex-col gap-1">
      {connections.map((c) => (
        <li key={c.id} className="flex items-center justify-between gap-2 px-3 py-1">
          <span className="truncate" title={c.name}>
            {c.name}
          </span>
          <EnvironmentBadge env={c.environment} />
        </li>
      ))}
    </ul>
  );
}

export function Shell({
  children,
  connectionsVersion,
}: {
  children: ReactNode;
  connectionsVersion: number;
}) {
  const t = useT();
  const { session, reload, meta } = useSession();
  const navigate = useNavigate();
  const signOut = async () => {
    await call(api.POST("/auth/logout")).catch(() => undefined);
    navigate("/");
    await reload();
  };

  return (
    <div className="flex min-h-screen flex-col">
      <a
        href="#main"
        className="sr-only focus:not-sr-only focus:absolute focus:top-2 focus:left-2 focus:z-50 focus:rounded-md focus:bg-accent focus:px-4 focus:py-2 focus:text-on-accent"
      >
        {t("nav.skip")}
      </a>
      <header className="flex flex-wrap items-center justify-between gap-4 border-b border-line bg-raised px-4 py-3">
        <span className="text-lg font-semibold">{t("app.name")}</span>
        <div className="flex flex-wrap items-center gap-3">
          <LanguageSwitch />
          <span className="text-sm text-muted">
            {t("nav.signed_in_as", { name: session.user?.display_name ?? "" })}
          </span>
          <Button onPress={signOut}>{t("nav.sign_out")}</Button>
        </div>
      </header>
      <div className="flex flex-1 flex-col md:flex-row">
        <nav
          aria-label={t("nav.main")}
          className="border-b border-line bg-surface p-4 md:w-64 md:border-r md:border-b-0"
        >
          <ul className="flex flex-col gap-1">
            <li>
              <NavLink to="/" end className={navClass}>
                {t("nav.home")}
              </NavLink>
            </li>
            <li>
              <NavLink to="/connections" className={navClass}>
                {t("nav.connections")}
              </NavLink>
            </li>
            {can(session, "users.manage") && (
              <li>
                <NavLink to="/users" className={navClass}>
                  {t("nav.users")}
                </NavLink>
              </li>
            )}
            {can(session, "audit.read") && (
              <li>
                <NavLink to="/audit" className={navClass}>
                  {t("nav.audit")}
                </NavLink>
              </li>
            )}
            <li>
              <NavLink to="/account" className={navClass}>
                {t("nav.account")}
              </NavLink>
            </li>
          </ul>
          <h2 className="mt-6 mb-2 px-3 text-sm font-semibold text-muted">
            {t("nav.connections_tree")}
          </h2>
          {/* A new key remounts the list, so it loads again after a change. */}
          <ConnectionList key={connectionsVersion} />
        </nav>
        <main id="main" tabIndex={-1} className="flex-1 p-6 outline-none">
          {children}
        </main>
      </div>
      <footer className="border-t border-line px-4 py-3 text-sm text-muted">
        <a href={meta.source_url} className="text-accent underline">
          {t("footer.source")}
        </a>{" "}
        · {t("footer.version", { version: meta.version })} · {t("footer.license")}
      </footer>
    </div>
  );
}

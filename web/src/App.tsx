// SPDX-License-Identifier: AGPL-3.0-only
import { lazy, Suspense, useCallback, useEffect, useMemo, useState } from "react";
import { RouterProvider } from "react-aria-components";
import { IntlProvider } from "react-intl";
import { BrowserRouter, Navigate, Route, Routes, useHref, useNavigate } from "react-router";
import { api, call, setCsrfToken, type Session } from "./api/client";
import { ReauthProvider } from "./components/Reauth";
import { Shell } from "./components/Shell";
import { catalogs, detectLocale, isLocale, type Locale, useT } from "./i18n";
import { AccountPage } from "./pages/Account";
import { AuditPage } from "./pages/Audit";
import {
  InvitePage,
  LoginPage,
  SecondFactorConfirmPage,
  SecondFactorSetupPage,
  SetupPage,
} from "./pages/Auth";
import { ConnectionsPage } from "./pages/Connections";
import { ExplorePage } from "./pages/Explore";
import { HomePage, NotFoundPage } from "./pages/Home";
import { UsersPage } from "./pages/Users";
import { TreeRefreshContext } from "./lib/tree";
import { can, SessionContext, type SessionContextValue } from "./session";

// The SQL editor brings CodeMirror; it loads only when the page is opened.
const NewTablePage = lazy(() =>
  import("./pages/NewTable").then((m) => ({ default: m.NewTablePage })),
);
const AccountsPage = lazy(() =>
  import("./pages/Accounts").then((m) => ({ default: m.AccountsPage })),
);
const ObjectPage = lazy(() => import("./pages/Object").then((m) => ({ default: m.ObjectPage })));
const ObjectEditorPage = lazy(() =>
  import("./pages/ObjectEditor").then((m) => ({ default: m.ObjectEditorPage })),
);
const BackupsPage = lazy(() => import("./pages/Backups").then((m) => ({ default: m.BackupsPage })));
const ConfigPage = lazy(() => import("./pages/Config").then((m) => ({ default: m.ConfigPage })));
const ExtensionsPage = lazy(() =>
  import("./pages/Extensions").then((m) => ({ default: m.ExtensionsPage })),
);
const ServerPage = lazy(() => import("./pages/Server").then((m) => ({ default: m.ServerPage })));
const SqlPage = lazy(() => import("./pages/Sql").then((m) => ({ default: m.SqlPage })));

const basename = new URL(document.baseURI).pathname.replace(/\/$/, "") || "/";

function Pages({ session }: { session: Session }) {
  const t = useT();
  const [connectionsVersion, setConnectionsVersion] = useState(0);
  const refreshTree = useCallback(() => setConnectionsVersion((v) => v + 1), []);
  if (!session.authenticated) {
    if (session.setup_required) return <SetupPage />;
    return (
      <Routes>
        <Route path="/invite" element={<InvitePage />} />
        <Route path="*" element={<LoginPage />} />
      </Routes>
    );
  }
  if (session.state === "mfa_required") return <SecondFactorConfirmPage />;
  if (session.state === "mfa_setup_required") return <SecondFactorSetupPage />;
  return (
    <ReauthProvider>
      <TreeRefreshContext.Provider value={refreshTree}>
        <Shell connectionsVersion={connectionsVersion}>
          <Routes>
            <Route path="/" element={<HomePage />} />
            <Route
              path="/connections"
              element={<ConnectionsPage onChanged={() => setConnectionsVersion((v) => v + 1)} />}
            />
            {can(session, "users.manage") && <Route path="/users" element={<UsersPage />} />}
            {can(session, "audit.read") && <Route path="/audit" element={<AuditPage />} />}
            <Route path="/explore" element={<ExplorePage />} />
            <Route
              path="/tables/new"
              element={
                <Suspense fallback={<p>{t("data.loading")}</p>}>
                  <NewTablePage />
                </Suspense>
              }
            />
            <Route
              path="/sql"
              element={
                <Suspense fallback={<p>{t("sql.loading")}</p>}>
                  <SqlPage />
                </Suspense>
              }
            />
            <Route
              path="/object"
              element={
                <Suspense fallback={<p>{t("data.loading")}</p>}>
                  <ObjectPage />
                </Suspense>
              }
            />
            <Route
              path="/object/new"
              element={
                <Suspense fallback={<p>{t("data.loading")}</p>}>
                  <ObjectEditorPage key="new" mode="new" />
                </Suspense>
              }
            />
            <Route
              path="/object/edit"
              element={
                <Suspense fallback={<p>{t("data.loading")}</p>}>
                  <ObjectEditorPage key="edit" mode="edit" />
                </Suspense>
              }
            />
            <Route
              path="/backups"
              element={
                <Suspense fallback={<p>{t("data.loading")}</p>}>
                  <BackupsPage />
                </Suspense>
              }
            />
            <Route
              path="/config"
              element={
                <Suspense fallback={<p>{t("data.loading")}</p>}>
                  <ConfigPage />
                </Suspense>
              }
            />
            <Route
              path="/extensions"
              element={
                <Suspense fallback={<p>{t("data.loading")}</p>}>
                  <ExtensionsPage />
                </Suspense>
              }
            />
            <Route
              path="/server"
              element={
                <Suspense fallback={<p>{t("data.loading")}</p>}>
                  <ServerPage />
                </Suspense>
              }
            />
            <Route
              path="/accounts"
              element={
                <Suspense fallback={<p>{t("data.loading")}</p>}>
                  <AccountsPage />
                </Suspense>
              }
            />
            <Route path="/account" element={<AccountPage />} />
            {/* Sign-in pages lead to the overview once the session exists. */}
            <Route path="/login" element={<Navigate to="/" replace />} />
            <Route path="/invite" element={<Navigate to="/" replace />} />
            <Route path="*" element={<NotFoundPage />} />
          </Routes>
        </Shell>
      </TreeRefreshContext.Provider>
    </ReauthProvider>
  );
}

function Root() {
  const navigate = useNavigate();
  const [session, setSession] = useState<Session | null>(null);
  const [meta, setMeta] = useState({
    version: "",
    source_url: "https://github.com/Musiker15/tuplekit",
  });
  const [chosen, setChosen] = useState<Locale | null>(null);
  const [failed, setFailed] = useState(false);

  const applySession = useCallback((s: Session) => {
    setCsrfToken(s.csrf_token);
    setSession(s);
    setFailed(false);
  }, []);

  const reload = useCallback(async () => {
    try {
      applySession(await call(api.GET("/session")));
    } catch {
      setFailed(true);
    }
  }, [applySession]);

  useEffect(() => {
    let active = true;
    call(api.GET("/session")).then(
      (s) => active && applySession(s),
      () => active && setFailed(true),
    );
    call(api.GET("/meta")).then(
      (m) => active && setMeta(m),
      () => undefined,
    );
    return () => {
      active = false;
    };
  }, [applySession]);

  const userLocale = session?.user?.locale;
  const locale: Locale = chosen ?? (isLocale(userLocale) ? userLocale : detectLocale());
  useEffect(() => {
    document.documentElement.lang = locale;
  }, [locale]);

  const value = useMemo<SessionContextValue | null>(
    () => (session ? { session, reload, locale, setLocale: setChosen, meta } : null),
    [session, reload, locale, meta],
  );

  return (
    <IntlProvider locale={locale} messages={catalogs[locale]} defaultLocale="en">
      {/* React Aria's RouterProvider takes the router's useHref hook itself, as documented. */}
      {/* oxlint-disable-next-line react/hooks */}
      <RouterProvider navigate={navigate} useHref={useHref}>
        {value ? (
          <SessionContext.Provider value={value}>
            <Pages session={value.session} />
          </SessionContext.Provider>
        ) : (
          <main id="main" className="p-8" aria-busy={!failed}>
            <p role={failed ? "alert" : "status"}>
              {failed ? catalogs[locale]["app.unreachable"] : catalogs[locale]["app.loading"]}
            </p>
          </main>
        )}
      </RouterProvider>
    </IntlProvider>
  );
}

export function App() {
  return (
    <BrowserRouter basename={basename}>
      <Root />
    </BrowserRouter>
  );
}

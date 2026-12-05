// SPDX-License-Identifier: AGPL-3.0-only
import { IntlProvider } from "react-intl";
import { catalogs, detectLocale, useT } from "./i18n";

const sourceUrl = "https://github.com/Musiker15/tuplekit";

function Home() {
  const t = useT();
  return (
    <div className="flex min-h-screen flex-col">
      <main id="main" className="flex-1 p-8">
        <h1 className="text-2xl font-semibold">{t("app.name")}</h1>
        <p>{t("app.tagline")}</p>
      </main>
      <footer className="p-4 text-sm">
        <a href={sourceUrl} className="underline">
          {t("footer.source")}
        </a>{" "}
        · {t("footer.license")}
      </footer>
    </div>
  );
}

const locale = detectLocale();

export function App() {
  return (
    <IntlProvider locale={locale} messages={catalogs[locale]} defaultLocale="en">
      <Home />
    </IntlProvider>
  );
}

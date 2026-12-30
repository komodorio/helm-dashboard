import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { mount } from "cypress/react";
import { MemoryRouter, Route, Routes } from "react-router";

import { AppContextProvider } from "../../context/AppContext";
import Revision from "../../pages/Revision";

const compare = /^Compare$/;
const diff = (version: string) =>
  `--- a/demo.yaml\n+++ b/demo.yaml\n@@ -1 +1 @@\n-image: installed\n+image: ${version}\n`;

function renderRevision(
  revision = 2,
  latest = "1.2.0",
  suggested = false,
  available = ["1.2.0", "1.1.0", "1.0.0"]
) {
  const chart = {
    chart_name: "demo",
    chart_ver: "1.0.0",
    chart: "demo-1.0.0",
    description: "Installed",
    updated: "2025-01-01T00:00:00Z",
  };
  const versions = available.map((version) => ({
    version,
    repository: "stable",
    urls: [],
  }));
  const diffRequest = cy.spy().as("diffRequest");
  const requests: { preview: string; version: string }[] = [];
  function respond(input: string, init?: RequestInit) {
    const { pathname, searchParams } = new URL(input, window.location.origin);
    const field = (name: string) => {
      const value = (init?.body as FormData).get(name);
      return typeof value === "string" ? value : "";
    };
    switch (pathname) {
      case "/api/helm/releases/default/demo/history":
        return Response.json([
          { ...chart, revision: 1, status: "superseded" },
          { ...chart, revision: 2, status: "deployed" },
        ]);
      case "/api/helm/repositories/latestver":
        return Response.json([
          { ...versions[0], version: latest, isSuggestedRepo: suggested },
        ]);
      case "/api/helm/repositories/versions":
        return Response.json(versions);
      case "/api/helm/repositories/values":
        return new Response("replicas: 1");
      case "/api/helm/releases/default/demo/values":
        return new Response("replicas: 3");
      case "/api/helm/releases/default/demo/manifests":
        return new Response(
          searchParams.get("revisionDiff") === "1"
            ? diff("historical")
            : "image: installed"
        );
      case "/diff":
        diffRequest(field("b"));
        return new Response(
          field("a") === "image: installed" ? diff(field("b")) : ""
        );
      case "/api/helm/releases/default/demo": {
        const preview = field("preview");
        const version = field("version");
        requests.push({ preview, version });
        expect(field("values")).to.equal("replicas: 3");
        // Avoid the full page reload that follows a successful upgrade.
        return preview === "true"
          ? Response.json({ manifest: version })
          : new Response("Upgrade intercepted", { status: 409 });
      }
      default:
        throw new Error(`Unexpected request: ${input}`);
    }
  }
  cy.stub(window, "fetch").callsFake((input: string, init?: RequestInit) =>
    Promise.resolve(respond(input, init))
  );
  if (!document.getElementById("portal")) {
    const portal = document.createElement("div");
    portal.id = "portal";
    document.body.appendChild(portal);
  }
  mount(
    <AppContextProvider>
      <QueryClientProvider
        client={
          new QueryClient({ defaultOptions: { queries: { retry: false } } })
        }
      >
        <MemoryRouter
          initialEntries={[
            `/local/default/demo/installed/revision/${revision}?tab=manifests`,
          ]}
        >
          <Routes>
            <Route
              path="/:context/:namespace/:chart/installed/revision/:revision"
              element={<Revision />}
            />
          </Routes>
        </MemoryRouter>
      </QueryClientProvider>
    </AppContextProvider>
  );
  cy.contains("button", "Manifests", { timeout: 20000 });
  return requests;
}

describe("Compare newer versions", () => {
  it("skips the diff when the versions list has no newer chart", () => {
    renderRevision(2, "1.2.0", false, ["1.0.0"]);
    cy.contains(compare).click();
    cy.contains("No newer chart versions available.");
    cy.get("#portal").should("not.contain", "Manifest changes:");
    cy.get("@diffRequest").should("not.have.been.called");
  });

  it("previews with installed values and closes without applying", () => {
    const requests = renderRevision();
    cy.contains("Check for new version");
    cy.contains(compare).click();
    cy.contains("Compare with:");
    cy.contains("Version to install:").should("not.exist");
    cy.get("#portal .d2h-wrapper").should("contain", "1.2.0");
    cy.contains("Confirm").should("not.exist");
    cy.contains("Force upgrade").should("not.exist");
    cy.get(".select__control").click();
    cy.contains("stable @ 1.0.0").should("not.exist");
    cy.contains("stable @ 1.1.0").click();
    cy.get("#portal .d2h-wrapper").should("contain", "1.1.0");
    cy.get("[role=combobox]").first().type("{enter}", { force: true });
    cy.contains("button", "Close").click();
    cy.get("#portal").should("be.empty");
    cy.then(() =>
      expect(requests).to.deep.equal([
        { preview: "true", version: "1.2.0" },
        { preview: "true", version: "1.1.0" },
      ])
    );
  });

  it("keeps the selected version and requires confirmation", () => {
    const requests = renderRevision();
    cy.contains(compare).click();
    cy.get(".select__control").click();
    cy.contains("stable @ 1.1.0").click();
    cy.get("#portal .d2h-wrapper").should("contain", "1.1.0");
    cy.contains("Continue to upgrade").click();
    cy.contains("Version to install:");
    cy.get(".select__single-value").should("contain", "1.1.0");
    cy.then(() =>
      expect(requests.every((r) => r.preview === "true")).to.equal(true)
    );
    cy.contains("button", "Confirm").click();
    cy.contains("Upgrade intercepted");
    cy.then(() =>
      expect(requests.filter((r) => r.preview !== "true")).to.deep.equal([
        { preview: "false", version: "1.1.0" },
      ])
    );
  });

  it("keeps revision comparisons available when up to date", () => {
    renderRevision(2, "1.0.0");
    cy.contains("Reconfigure");
    cy.contains("Check for new version");
    cy.contains(compare).should("not.exist");
    cy.contains("Diff with previous").click();
    cy.get(".d2h-wrapper").should("contain", "historical");
  });

  it("hides comparison on historical revisions", () => {
    renderRevision(1);
    cy.contains("Upgrade to 1.2.0");
    cy.contains(compare).should("not.exist");
  });

  it("keeps repository suggestions separate", () => {
    renderRevision(2, "1.2.0", true);
    cy.contains("Add repository for it: stable");
    cy.contains(compare).should("not.exist");
  });
});

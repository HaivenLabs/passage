"use client";

import Link from "next/link";
import { useEffect, useState } from "react";
import { Footer, Topbar } from "../../components/Brand";
import { Loading } from "../../components/Loading";
import type { Product, Session } from "../../lib/api";
import { passageApi, PassageApiError, productName } from "../../lib/api";
type ProductRow = {
  key: Product;
  name: string;
  description: string;
  url?: string;
  granted: boolean;
};
const fallbackProducts: ProductRow[] = [
  {
    key: "qurl",
    name: "qurl",
    description: "Create and manage beautiful QR experiences.",
    granted: true,
  },
  { key: "heard", name: "Heard", description: "Turn guest feedback into loyalty.", granted: true },
];
export default function AccountPage() {
  const [session, setSession] = useState<Session | null>(null);
  const [products, setProducts] = useState<ProductRow[]>(fallbackProducts);
  const [error, setError] = useState("");
  useEffect(() => {
    Promise.all([passageApi.me(), passageApi.productAccess()])
      .then(([me, access]) => {
        setSession(me);
        setProducts(access.products);
      })
      .catch((e) =>
        setError(e instanceof PassageApiError ? e.message : "We could not load your account."),
      );
  }, []);
  async function logout() {
    await passageApi.logout();
    window.location.assign("/");
  }
  if (!session && !error)
    return (
      <>
        <Topbar />
        <main className="main">
          <Loading />
        </main>
      </>
    );
  const orgs =
    session?.organizations ?? (session?.activeOrganization ? [session.activeOrganization] : []);
  const user = session?.user;
  return (
    <div className="page-shell">
      <Topbar signedIn onLogout={logout} />
      <main className="main dashboard">
        <div className="dashboard-header">
          <div>
            <div className="eyebrow">Your Passage account</div>
            <h1>Good to see you{user?.name ? `, ${user.name.split(" ")[0]}` : ""}.</h1>
            <p>{user?.email ?? "Manage your identity and connected Haiven workspaces."}</p>
          </div>
          <div className="header-actions">
            <Link className="button secondary" href="/admin">
              Manage workspaces
            </Link>
          </div>
        </div>
        {error && <div className="notice error">{error}</div>}
        <section className="card-grid">
          <div className="card">
            <div className="eyebrow">Active workspace</div>
            <div className="metric" style={{ fontSize: 26 }}>
              {session?.activeOrganization?.name ?? "Personal"}
            </div>
            <p>
              {session?.activeOrganization?.role
                ? `${session.activeOrganization.role} access`
                : "Your personal workspace"}
            </p>
          </div>
          <div className="card">
            <div className="eyebrow">Connected products</div>
            <div className="metric">{products.filter((product) => product.granted).length}</div>
            <p>Ready for this workspace</p>
          </div>
          <div className="card">
            <div className="eyebrow">Account status</div>
            <div className="metric" style={{ fontSize: 26, color: "var(--green)" }}>
              Verified
            </div>
            <p>Security checks are up to date</p>
          </div>
        </section>
        <section>
          <div className="section-title">
            <h2>Launch a product</h2>
            <span className="badge">{session?.activeOrganization?.name ?? "Personal"}</span>
          </div>
          <div className="product-list">
            {products.length ? (
              products.map((product) => (
                <div className="product-row" key={product.key}>
                  <div className="product-left">
                    <div className={`product-icon ${product.key}`}>
                      {product.key === "qurl" ? "q" : product.key === "heard" ? "h" : "p"}
                    </div>
                    <div>
                      <h3>{product.name || productName(product.key)}</h3>
                      <p>{product.description}</p>
                    </div>
                  </div>
                  <div className="product-actions">
                    {product.granted ? (
                      <>
                        <span className="badge">Access granted</span>
                        <a className="button" href={`/launch/${product.key}`}>
                          Open {product.name || productName(product.key)}
                        </a>
                      </>
                    ) : (
                      <span className="badge" style={{ background: "#f2f1eb", color: "#766e59" }}>
                        Not available
                      </span>
                    )}
                  </div>
                </div>
              ))
            ) : (
              <div className="empty">
                <h3>No products connected yet</h3>
                <p>When a Haiven product is ready for your account, it will appear here.</p>
              </div>
            )}
          </div>
        </section>
        <section className="card">
          <div className="section-title">
            <h2>Workspaces</h2>
            <Link className="small-link" href="/admin">
              View all
            </Link>
          </div>
          {orgs.length ? (
            orgs.slice(0, 3).map((org) => (
              <div
                className="org-card"
                key={org.id}
                style={{ padding: "13px 0", borderTop: "1px solid var(--line)" }}
              >
                <div className="org-info">
                  <div className="org-avatar">{org.name.slice(0, 1).toUpperCase()}</div>
                  <div>
                    <div className="org-name">{org.name}</div>
                    <div className="org-meta">
                      {org.role ?? "Member"} ·{" "}
                      {org.productAccess?.length ?? products.filter((p) => p.granted).length}{" "}
                      products
                    </div>
                  </div>
                </div>
                {org.id === session?.activeOrganization?.id && (
                  <span className="badge">Active</span>
                )}
              </div>
            ))
          ) : (
            <div className="empty">
              <h3>Your personal workspace is ready</h3>
              <p>Create an organization when you are ready to work with a team.</p>
              <Link
                className="button secondary"
                href="/admin"
                style={{ display: "inline-block", marginTop: 16 }}
              >
                Create workspace
              </Link>
            </div>
          )}
        </section>
      </main>
      <Footer />
    </div>
  );
}

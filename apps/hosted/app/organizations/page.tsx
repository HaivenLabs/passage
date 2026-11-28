"use client";

import type { FormEvent } from "react";
import { useEffect, useState } from "react";
import Link from "next/link";
import { Footer, Topbar } from "../../components/Brand";
import { Loading } from "../../components/Loading";
import type { Organization, Session } from "../../lib/api";
import { passageApi, PassageApiError } from "../../lib/api";

export default function OrganizationsPage() {
  const [session, setSession] = useState<Session | null>(null);
  const [organizations, setOrganizations] = useState<Organization[]>([]);
  const [name, setName] = useState("");
  const [showCreate, setShowCreate] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [message, setMessage] = useState("");
  useEffect(() => {
    Promise.all([passageApi.me(), passageApi.organizations()])
      .then(([me, result]) => {
        setSession(me);
        setOrganizations(result.organizations);
      })
      .catch((e) =>
        setError(e instanceof PassageApiError ? e.message : "We could not load your workspaces."),
      );
  }, []);
  async function switchTo(id: string) {
    setBusy(true);
    setError("");
    try {
      await passageApi.switchOrganization(id);
      const active = organizations.find((org) => org.id === id);
      setSession((current) => (current ? { ...current, activeOrganization: active } : current));
      setMessage("Workspace switched.");
    } catch (e) {
      setError(e instanceof PassageApiError ? e.message : "We could not switch workspaces.");
    }
    setBusy(false);
  }
  async function create(event: FormEvent) {
    event.preventDefault();
    if (!name.trim()) return;
    setBusy(true);
    setError("");
    try {
      const result = await passageApi.createOrganization({ name: name.trim() });
      setOrganizations((current) => [...current, result]);
      setSession((current) =>
        current
          ? {
              ...current,
              activeOrganization: result,
              organizations: [...(current.organizations ?? []), result],
            }
          : current,
      );
      setMessage(`${result.name} is ready.`);
      setName("");
      setShowCreate(false);
    } catch (e) {
      setError(e instanceof PassageApiError ? e.message : "We could not create that workspace.");
    }
    setBusy(false);
  }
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
  return (
    <div className="page-shell">
      <Topbar signedIn onLogout={logout} />
      <main className="main dashboard">
        <Link href="/account" className="back-link">
          ← Back to account
        </Link>
        <div className="dashboard-header">
          <div>
            <div className="eyebrow">Account context</div>
            <h1>Your workspaces</h1>
            <p>Keep personal work separate from the teams you build with.</p>
          </div>
          <button className="button" onClick={() => setShowCreate((value) => !value)}>
            {showCreate ? "Close" : "New workspace"}
          </button>
        </div>
        {error && <div className="notice error">{error}</div>}
        {message && <div className="notice success">{message}</div>}
        {showCreate && (
          <form className="card split" onSubmit={create}>
            <div className="field">
              <label htmlFor="org-name">Workspace name</label>
              <input
                id="org-name"
                required
                autoFocus
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder="Acme Studio"
              />
              <span className="field-help">Use the name your team will recognize.</span>
            </div>
            <div style={{ display: "flex", alignItems: "end" }}>
              <button className="button full" disabled={busy}>
                {busy ? "Creating…" : "Create workspace"}
              </button>
            </div>
          </form>
        )}
        <section className="product-list">
          {organizations.length ? (
            organizations.map((org) => (
              <div className="product-row" key={org.id}>
                <div className="org-info">
                  <div className="org-avatar">{org.name.slice(0, 1).toUpperCase()}</div>
                  <div>
                    <div className="org-name">{org.name}</div>
                    <div className="org-meta">
                      {org.role ?? "Member"}
                      {org.slug ? ` · ${org.slug}` : ""}
                    </div>
                  </div>
                </div>
                <div className="product-actions">
                  {org.id === session?.activeOrganization?.id ? (
                    <span className="badge">Active workspace</span>
                  ) : (
                    <button
                      className="button secondary"
                      disabled={busy}
                      onClick={() => switchTo(org.id)}
                    >
                      Switch here
                    </button>
                  )}
                </div>
              </div>
            ))
          ) : (
            <div className="empty">
              <h3>No organizations yet</h3>
              <p>
                Your personal workspace is available. Create an organization when you are ready.
              </p>
            </div>
          )}
        </section>
      </main>
      <Footer />
    </div>
  );
}

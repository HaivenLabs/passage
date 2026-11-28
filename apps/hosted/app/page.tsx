import Link from "next/link";
import { Footer, Topbar } from "../components/Brand";

export default function HomePage() {
  return (
    <div className="page-shell marketing-shell">
      <Topbar />
      <main className="main">
        <section style={{ maxWidth: 820, padding: "12vh 0 10vh" }}>
          <div className="eyebrow">Haiven identity, made simple</div>
          <h1
            style={{
              fontFamily: "'Space Grotesk', sans-serif",
              fontSize: "clamp(48px, 8vw, 86px)",
              letterSpacing: "-.08em",
              lineHeight: 0.95,
              maxWidth: 760,
              margin: "20px 0 24px",
            }}
          >
            One account.
            <br />
            <span style={{ color: "var(--marketing-accent)" }}>Every product.</span>
          </h1>
          <p
            style={{
              color: "var(--marketing-copy)",
              fontSize: 19,
              lineHeight: 1.55,
              maxWidth: 530,
              margin: 0,
            }}
          >
            Passage keeps your Haiven work connected, secure, and ready when you are. Create an
            account once and move freely between the tools you use.
          </p>
          <div style={{ display: "flex", gap: 12, flexWrap: "wrap", marginTop: 30 }}>
            <Link className="button" href="/register">
              Create your account
            </Link>
            <Link className="button secondary" href="/login">
              Sign in
            </Link>
          </div>
        </section>
        <section className="card-grid" style={{ maxWidth: 960 }}>
          <div className="card">
            <div className="eyebrow">01</div>
            <h3 style={{ marginTop: 17 }}>A calm start</h3>
            <p>
              Sign up in under a minute. We will keep your place if you came from another Haiven
              product.
            </p>
          </div>
          <div className="card">
            <div className="eyebrow">02</div>
            <h3 style={{ marginTop: 17 }}>Your work, together</h3>
            <p>Switch between personal and organization workspaces without signing in again.</p>
          </div>
          <div className="card">
            <div className="eyebrow">03</div>
            <h3 style={{ marginTop: 17 }}>Built for trust</h3>
            <p>Clear access, secure sessions, and simple recovery when you need it.</p>
          </div>
        </section>
      </main>
      <Footer />
    </div>
  );
}

import Link from "next/link";
import { Brand } from "./Brand";
import type { Product } from "../lib/api";

export function AuthFrame({
  children,
  title,
  description,
  eyebrow = "One account. Every Haiven product.",
  product,
}: {
  children: React.ReactNode;
  title: string;
  description: string;
  eyebrow?: string;
  product?: Product | null;
}) {
  const heard = product === "heard";
  const qurl = product === "qurl";
  const heardURL = process.env.NEXT_PUBLIC_HEARD_URL ?? "http://localhost:3010";
  const qurlURL = process.env.NEXT_PUBLIC_QURL_URL ?? "https://localhost:3000/product";
  return (
    <div
      className={`page-shell${heard ? " heard-auth" : qurl ? " qurl-auth" : ""}`}
      data-haiven-product={heard ? "heard" : qurl ? "qurl" : undefined}
    >
      <div className="topbar">
        {heard ? (
          <a className="heard-brand" href={heardURL}>
            heard<span>.</span>
          </a>
        ) : qurl ? (
          <a className="qurl-brand" href={qurlURL}>qurl<span>.</span></a>
        ) : (
          <Brand />
        )}
        {heard ? (
          <a className="quiet-link" href={heardURL}>
            Back to heard
          </a>
        ) : qurl ? (
          <a className="quiet-link" href={qurlURL.replace(/\/product\/?$/, "/")}>Back to qurl</a>
        ) : (
          <Link className="quiet-link" href="/">
            Back to Passage
          </Link>
        )}
      </div>
      <main className="main center-stage">
        <section className="auth-grid">
          <aside className="auth-aside">
            <div className="eyebrow">{heard || qurl ? "Secure customer access" : eyebrow}</div>
            <h1>{title}</h1>
            <p>{description}</p>
            <div className="aside-note">
              <span /> Secure by default
            </div>
          </aside>
          <div className="auth-panel">{children}</div>
        </section>
      </main>
    </div>
  );
}

export function AuthError({ message }: { message?: string }) {
  return message ? (
    <div className="notice error" role="alert">
      {message}
    </div>
  ) : null;
}

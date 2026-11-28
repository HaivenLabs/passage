import Link from "next/link";

export function Brand() {
  return (
    <Link className="brand" href="/">
      <img className="brand-logo" src="/brand/haiven_labs_logos.svg" alt="Passage" />
    </Link>
  );
}

export function Topbar({
  signedIn = false,
  onLogout,
}: {
  signedIn?: boolean;
  onLogout?: () => void;
}) {
  return (
    <header className="topbar">
      <div className="topbar-inner">
      <Brand />
      <div className="topbar-actions">
        {signedIn ? (
          <>
            <Link className="quiet-link" href="/product">
              Account
            </Link>
            <button className="button secondary" onClick={onLogout}>
              Sign out
            </button>
          </>
        ) : (
          <>
            <Link className="quiet-link" href="/login">
              Sign in
            </Link>
            <Link className="button" href="/register">
              Create account
            </Link>
          </>
        )}
      </div>
      <details className="topbar-mobile-menu">
        <summary aria-label="Open navigation"><span className="topbar-menu-lines" aria-hidden="true" /></summary>
        <div className="topbar-mobile-panel">
          {signedIn ? <><Link href="/product">Account</Link><button onClick={onLogout}>Sign out</button></> : <><Link href="/login">Sign in</Link><Link className="topbar-mobile-primary" href="/register">Create account</Link></>}
        </div>
      </details>
      </div>
    </header>
  );
}

export function Footer() {
  return <footer className="footer">Passage · secure identity for Haiven products</footer>;
}

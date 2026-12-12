import {
  Activity,
  ArrowLeftRight,
  Box,
  Gauge,
  History,
  LayoutDashboard,
  LogOut,
  Menu,
  Play,
  CalendarClock,
  LibraryBig,
  Webhook,
  X,
} from "lucide-react";
import { useState, type ReactNode } from "react";
import { NavLink, useNavigate } from "react-router-dom";
import { useAuth } from "../context/AuthContext";

const navItems = [
  { to: "/", label: "Overview", icon: LayoutDashboard, end: true },
  { to: "/applications", label: "Applications", icon: Box, end: false },
  { to: "/endpoints", label: "API Endpoints", icon: Webhook, end: false },
  { to: "/test-configs/new", label: "Test Config", icon: Play, end: false },
  { to: "/tests", label: "Test History", icon: History, end: true },
  { to: "/schedules", label: "Scheduled Tests", icon: CalendarClock, end: false },
  { to: "/templates", label: "Template Library", icon: LibraryBig, end: false },
  { to: "/tests/compare", label: "Compare Runs", icon: ArrowLeftRight, end: false },
];

export function AppShell({ children }: { children: ReactNode }) {
  const { user, logout } = useAuth();
  const navigate = useNavigate();
  const [mobileOpen, setMobileOpen] = useState(false);

  const handleLogout = async () => {
    await logout();
    navigate("/login");
  };

  return (
    <div className="app-layout">
      <aside className={`sidebar ${mobileOpen ? "sidebar-open" : ""}`} aria-label="Main navigation">
        <div className="sidebar-brand">
          <div className="brand-mark">
            <Gauge size={20} aria-hidden="true" />
          </div>
          <div>
            <div className="brand-title">PerTaaS</div>
            <div className="brand-sub">k6 Control Plane</div>
          </div>
          <button
            type="button"
            className="mobile-close"
            onClick={() => setMobileOpen(false)}
            aria-label="Close navigation"
          >
            <X size={18} />
          </button>
        </div>

        <nav className="sidebar-nav">
          {navItems.map((item) => {
            const Icon = item.icon;
            return (
              <NavLink
                key={item.to}
                to={item.to}
                end={item.end}
                onClick={() => setMobileOpen(false)}
                className={({ isActive }) =>
                  `nav-link ${isActive ? "nav-link-active" : ""}`
                }
              >
                <Icon size={17} aria-hidden="true" />
                <span>{item.label}</span>
              </NavLink>
            );
          })}
        </nav>

        <div className="sidebar-footer">
          <div className="user-pill">
            <Activity size={16} className="muted-icon" aria-hidden="true" />
            <div className="user-meta">
              <div className="user-name">{user?.name ?? "Developer"}</div>
              <div className="user-email">{user?.email ?? ""}</div>
            </div>
          </div>
          <button type="button" className="btn btn-ghost btn-block" onClick={handleLogout}>
            <LogOut size={16} aria-hidden="true" />
            <span>Sign out</span>
          </button>
        </div>
      </aside>

      {mobileOpen ? (
        <div
          className="sidebar-backdrop"
          onClick={() => setMobileOpen(false)}
          aria-hidden="true"
        />
      ) : null}

      <div className="main-area">
        <header className="mobile-topbar">
          <button
            type="button"
            className="btn btn-ghost btn-sm"
            onClick={() => setMobileOpen(true)}
            aria-label="Open navigation"
          >
            <Menu size={18} />
          </button>
          <span className="mobile-brand">PerTaaS</span>
        </header>
        <main className="page-container">{children}</main>
      </div>
    </div>
  );
}

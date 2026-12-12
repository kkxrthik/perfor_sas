import type { ReactNode } from "react";
import { BrowserRouter, Navigate, Route, Routes } from "react-router-dom";
import { AppShell } from "./components/AppShell";
import { LoadingState } from "./components/StateFeedback";
import { AuthProvider, useAuth } from "./context/AuthContext";
import { ApplicationDetailPage } from "./pages/ApplicationDetailPage";
import { ApplicationsPage } from "./pages/ApplicationsPage";
import { DashboardPage } from "./pages/DashboardPage";
import { EndpointsPage } from "./pages/EndpointsPage";
import { LoginPage } from "./pages/LoginPage";
import { RegisterPage } from "./pages/RegisterPage";
import { TestConfigPage } from "./pages/TestConfigPage";
import { TestComparePage } from "./pages/TestComparePage";
import { TestExecutionPage } from "./pages/TestExecutionPage";
import { TestHistoryPage } from "./pages/TestHistoryPage";
import { TestResultsPage } from "./pages/TestResultsPage";
import { ScheduledTestsPage } from "./pages/ScheduledTestsPage";
import { TemplateLibraryPage } from "./pages/TemplateLibraryPage";

function ProtectedRoute({ children }: { children: ReactNode }) {
  const { isAuthenticated, loading } = useAuth();

  if (loading) {
    return (
      <div className="auth-shell">
        <LoadingState message="Verifying session..." />
      </div>
    );
  }
  if (!isAuthenticated) {
    return <Navigate to="/login" replace />;
  }
  return <AppShell>{children}</AppShell>;
}

function PublicOnlyRoute({ children }: { children: ReactNode }) {
  const { isAuthenticated, loading } = useAuth();

  if (loading) {
    return (
      <div className="auth-shell">
        <LoadingState message="Loading..." />
      </div>
    );
  }
  if (isAuthenticated) {
    return <Navigate to="/" replace />;
  }
  return <>{children}</>;
}

export function AppRoutes() {
  return (
    <Routes>
      <Route
        path="/login"
        element={
          <PublicOnlyRoute>
            <LoginPage />
          </PublicOnlyRoute>
        }
      />
      <Route
        path="/register"
        element={
          <PublicOnlyRoute>
            <RegisterPage />
          </PublicOnlyRoute>
        }
      />

      <Route
        path="/"
        element={
          <ProtectedRoute>
            <DashboardPage />
          </ProtectedRoute>
        }
      />
      <Route
        path="/applications"
        element={
          <ProtectedRoute>
            <ApplicationsPage />
          </ProtectedRoute>
        }
      />
      <Route
        path="/applications/:id"
        element={
          <ProtectedRoute>
            <ApplicationDetailPage />
          </ProtectedRoute>
        }
      />
      <Route
        path="/applications/:id/endpoints"
        element={
          <ProtectedRoute>
            <EndpointsPage />
          </ProtectedRoute>
        }
      />
      <Route
        path="/endpoints"
        element={
          <ProtectedRoute>
            <EndpointsPage />
          </ProtectedRoute>
        }
      />
      <Route
        path="/test-configs/new"
        element={
          <ProtectedRoute>
            <TestConfigPage />
          </ProtectedRoute>
        }
      />
      <Route
        path="/tests"
        element={
          <ProtectedRoute>
            <TestHistoryPage />
          </ProtectedRoute>
        }
      />
      <Route path="/schedules" element={<ProtectedRoute><ScheduledTestsPage /></ProtectedRoute>} />
      <Route path="/templates" element={<ProtectedRoute><TemplateLibraryPage /></ProtectedRoute>} />
      <Route
        path="/tests/compare"
        element={
          <ProtectedRoute>
            <TestComparePage />
          </ProtectedRoute>
        }
      />
      <Route
        path="/tests/:id"
        element={
          <ProtectedRoute>
            <TestExecutionPage />
          </ProtectedRoute>
        }
      />
      <Route
        path="/tests/:id/results"
        element={
          <ProtectedRoute>
            <TestResultsPage />
          </ProtectedRoute>
        }
      />
      <Route path="*" element={<Navigate to="/" replace />} />
    </Routes>
  );
}

function App() {
  return (
    <AuthProvider>
      <BrowserRouter>
        <AppRoutes />
      </BrowserRouter>
    </AuthProvider>
  );
}

export default App;

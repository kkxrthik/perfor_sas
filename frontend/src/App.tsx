const stackItems = [
  { label: "Frontend", value: "React + TypeScript + Vite" },
  { label: "Backend", value: "Go" },
  { label: "Database", value: "PostgreSQL" },
  { label: "Load Engine", value: "k6" },
  { label: "Orchestration", value: "Docker & Kubernetes" },
];

function App() {
  return (
    <main className="landing">
      <span className="badge">Performance Testing as a Service</span>
      <h1>PerTaaS</h1>
      <p className="subtitle">
        Cloud-native load and performance testing orchestration platform powered by k6, Go, and Kubernetes.
      </p>
      <section className="stack-grid" aria-label="Platform stack">
        {stackItems.map((item) => (
          <div key={item.label} className="stack-card">
            <strong>{item.label}</strong>
            <span>{item.value}</span>
          </div>
        ))}
      </section>
    </main>
  );
}

export default App;

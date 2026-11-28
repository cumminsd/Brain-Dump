import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { Call } from "@wailsio/runtime";
import { App, type HealthReport, type SystemGateway } from "./App";
import "./styles.css";

const wailsSystemGateway: SystemGateway = {
  async getHealthStatus(): Promise<HealthReport> {
    return await Call.ByName(
      "github.com/darin/braindump/internal/bootstrap.SystemService.HealthStatus",
    );
  },
};

const rootEl = document.getElementById("root");
if (!rootEl) {
  throw new Error("Fatal UI bootstrap error: #root element missing");
}

createRoot(rootEl).render(
  <StrictMode>
    <App gateway={wailsSystemGateway} />
  </StrictMode>,
);

import "@testing-library/jest-dom/vitest";
import { render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, expect, it, vi } from "vitest";
import { api } from "../api/client";
import { ScheduledTestsPage } from "../pages/ScheduledTestsPage";

afterEach(()=>vi.restoreAllMocks());
it("shows schedule form and handles an empty schedule list",async()=>{
 vi.spyOn(api,"listSchedules").mockResolvedValue({schedules:[]});
 vi.spyOn(api,"listTestConfigs").mockResolvedValue({test_configurations:[]});
 render(<MemoryRouter><ScheduledTestsPage/></MemoryRouter>);
 expect(await screen.findByRole("heading",{name:"Scheduled tests"})).toBeInTheDocument();
 expect(screen.getByLabelText("Frequency")).toBeInTheDocument();
 expect(await screen.findByText("No schedules yet.")).toBeInTheDocument();
});

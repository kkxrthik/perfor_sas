import "@testing-library/jest-dom/vitest";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { afterEach, expect, it, vi } from "vitest";
import { api } from "../api/client";
import { TemplateLibraryPage } from "../pages/TemplateLibraryPage";

function Destination(){const loc=useLocation();return <output>{loc.pathname} {JSON.stringify(loc.state)}</output>}
afterEach(()=>vi.restoreAllMocks());
it("loads a template into the existing test configuration workflow",async()=>{
 const template={id:"builtin-id",name:"Smoke Performance",description:"Quick check",category:"Load Profile",visibility:"PLATFORM" as const,version:1,created_at:"",updated_at:"",configuration:{url:"",method:"GET" as const,virtual_users:1,duration_seconds:30,timeout_seconds:10,headers:{Accept:"application/json"},auth:{type:"none" as const}}};
 vi.spyOn(api,"listTemplates").mockResolvedValue({templates:[template]});vi.spyOn(api,"listTestConfigs").mockResolvedValue({test_configurations:[]});vi.spyOn(api,"useTemplate").mockResolvedValue({configuration:template.configuration});
 render(<MemoryRouter initialEntries={["/templates"]}><Routes><Route path="/templates" element={<TemplateLibraryPage/>}/><Route path="/test-configs/new" element={<Destination/>}/></Routes></MemoryRouter>);
 await userEvent.click(await screen.findByRole("button",{name:"Use template"}));
 expect(await screen.findByText(/\/test-configs\/new/)).toBeInTheDocument();expect(screen.getByText(/"virtual_users":1/)).toBeInTheDocument();
});

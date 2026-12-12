import { createWorkshopSessionHeaders } from "@fpl/core-ui/auth";

export {
  AUTH_REQUIRED_EVENT,
  notifyAuthRequired,
  notifyPermissionsChanged,
} from "@fpl/core-ui/auth";

export const APPLICATION_ID = "dsh-thought-workshop";
export const { getCsrfToken, applySessionHeaders } =
  createWorkshopSessionHeaders({
    application: APPLICATION_ID,
    csrfCookie:
      import.meta.env.VITE_FPL_SERVICE === "management"
        ? "fpl_management_csrf"
        : "dsh_thought_workshop_csrf",
  });

import { useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { useRouter } from "@/lib/navigation";

import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { setUserActive, setUserActiveInvalidates } from "@/api/hooks/users";
import { useStartImpersonation } from "@/api/hooks/session";
import { toast } from "@/hooks/use-toast";
import { settleAction } from "@/lib/thrown-error";
import type { VUser } from "@/api/types.gen";

import { useTestAccount } from "./use-test-account";

/**
 * Everything an admin can do to one account, behind the row's own mark.
 *
 * The roster used to carry two icon buttons in two different columns — one to
 * impersonate, one to toggle access. Both are the same kind of thing (an act
 * on this account) and neither is a fact about the account, so they moved into
 * the one menu the members roster already uses, and the columns went back to
 * carrying only what they name.
 *
 * The confirmations stay as they were: shadcn dialogs, same words, same
 * consequences. Because the menu unmounts when an item is chosen, each dialog
 * is opened from state rather than from a trigger inside the menu.
 */
export function UserActionsCell({ user }: { user: VUser }) {
  const [impersonateOpen, setImpersonateOpen] = useState(false);
  const [statusOpen, setStatusOpen] = useState(false);
  const [isBusy, setIsLoading] = useState(false);
  const router = useRouter();

  const isActive = user.deactivated_at === null;
  // Unchanged from the icon-button era: there is nothing to see as an admin,
  // and a deactivated account cannot be signed in as.
  const canImpersonate = !user.is_admin && isActive;

  const testAccount = useTestAccount(user);
  const startImpersonation = useStartImpersonation();
  const queryClient = useQueryClient();
  const isLoading = isBusy || testAccount.isLoading;

  const handleImpersonate = async () => {
    setIsLoading(true);
    try {
      const result = await settleAction(() =>
        startImpersonation.mutateAsync({ user_id: user.id }),
      );
      if (result.success) {
        toast({
          title: "Impersonating",
          description: `Now viewing as ${user.name}`,
        });
        setImpersonateOpen(false);
        router.push("/");
        router.refresh();
      } else {
        toast({
          title: "Error",
          description: result.error || "Failed to impersonate user",
          variant: "destructive",
        });
      }
    } finally {
      setIsLoading(false);
    }
  };

  const handleStatusChange = async () => {
    setIsLoading(true);
    try {
      // The old action's failure, of any kind, threw into the catch below and
      // showed one fixed message; the API's own message is not used.
      const updatedUser = await setUserActive({
        id: user.id,
        update: { active: !isActive },
      });
      if (!updatedUser) throw new Error("User not found");
      for (const queryKey of setUserActiveInvalidates) {
        void queryClient.invalidateQueries({ queryKey });
      }

      toast({
        title: "Success",
        description: `User ${updatedUser.name} has been ${!isActive ? "activated" : "deactivated"}`,
      });

      setStatusOpen(false);
    } catch (error) {
      console.error(error);
      toast({
        title: "Error",
        description: "Failed to update user status",
        variant: "destructive",
      });
    } finally {
      setIsLoading(false);
    }
  };

  return (
    <span className="rowact">
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <button
            type="button"
            className="menu"
            disabled={isLoading}
            aria-label={`Manage ${user.name}`}
          >
            {isLoading ? "·" : "⋯"}
          </button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end">
          {/* The menu opens at the right edge of the column, a good way from
              the name it acts on, and every item is a verb with no subject. It
              says whose account it is before it offers to deactivate it. */}
          <DropdownMenuLabel className="riso-menu-heading">
            {user.name}
          </DropdownMenuLabel>
          <DropdownMenuSeparator className="riso-menu-sep" />
          {/* Writing to someone is not undoing anything, so it sits with
              Impersonate rather than beside the deactivation. It leaves for a
              page of its own: a subject and a message are more than a menu
              should try to hold. */}
          {user.email && (
            <DropdownMenuItem
              onClick={() => router.push(`/admin/users/${user.id}/email`)}
            >
              Send email…
            </DropdownMenuItem>
          )}
          {canImpersonate && (
            <DropdownMenuItem onClick={() => setImpersonateOpen(true)}>
              Impersonate
            </DropdownMenuItem>
          )}
          {(user.email || canImpersonate) && (
            <DropdownMenuSeparator className="riso-menu-sep" />
          )}
          <DropdownMenuItem onClick={() => void testAccount.toggle()}>
            {testAccount.label}
          </DropdownMenuItem>
          <DropdownMenuItem
            className={isActive ? "danger" : undefined}
            onClick={() => setStatusOpen(true)}
          >
            {isActive ? "Deactivate account" : "Activate account"}
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>

      <Dialog open={impersonateOpen} onOpenChange={setImpersonateOpen}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>Impersonate User?</DialogTitle>
            <DialogDescription>
              You will view the app as {user.name}. Your admin session remains
              active - click &quot;Stop Impersonating&quot; in the banner to
              return to your own view.
            </DialogDescription>
          </DialogHeader>
          <DialogFooter className="hxf">
            <button
              type="button"
              className="quit"
              onClick={() => setImpersonateOpen(false)}
              disabled={isLoading}
            >
              Cancel
            </button>
            <button
              type="button"
              className="submit"
              onClick={handleImpersonate}
              disabled={isLoading}
            >
              {isLoading ? "Starting…" : "Impersonate"}
              <span className="arrow" aria-hidden="true">
                →
              </span>
            </button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog open={statusOpen} onOpenChange={setStatusOpen}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>
              {isActive ? "Deactivate User?" : "Activate User?"}
            </DialogTitle>
            <DialogDescription>
              {isActive
                ? `Are you sure you want to deactivate ${user.name}? They will no longer be able to access the system.`
                : `Are you sure you want to activate ${user.name}? They will regain access to the system.`}
            </DialogDescription>
          </DialogHeader>
          <DialogFooter className="hxf">
            <button
              type="button"
              className="quit"
              onClick={() => setStatusOpen(false)}
              disabled={isLoading}
            >
              Cancel
            </button>
            {/* Deactivating takes someone's access away, so it is the second
                ink, like every other undoing on these sheets. */}
            <button
              type="button"
              className={isActive ? "submit danger" : "submit"}
              onClick={handleStatusChange}
              disabled={isLoading}
            >
              {isLoading ? "Updating…" : isActive ? "Deactivate" : "Activate"}
              <span className="arrow" aria-hidden="true">
                →
              </span>
            </button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </span>
  );
}

import { useState } from "react";
import { Check } from "lucide-react";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Field } from "@/components/form-sheet/form-sheet";
import { Spinner } from "@/components/ui/spinner";
import {
  Command,
  CommandEmpty,
  CommandGroup,
  CommandInput,
  CommandItem,
  CommandList,
} from "@/components/ui/command";
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from "@/components/ui/popover";
import { TestMark } from "@/components/test-mark";
import { cn } from "@/lib/utils";
import { useServerAction } from "@/hooks/use-server-action";
import {
  addCompetitionMemberById,
  addCompetitionMemberByIdInvalidates,
  useEligibleMembers,
} from "@/api/hooks/competition-members";
import type { CompetitionRole, EligibleMember } from "@/api/types.gen";
import { describeThrownError } from "@/lib/thrown-error";

type EligibleUser = EligibleMember;

function formatUserLabel(user: EligibleUser): string {
  return user.username ? `${user.name} (${user.username})` : user.name;
}

interface InviteMemberDialogProps {
  competitionId: number;
  isOpen: boolean;
  onClose: () => void;
}

export function InviteMemberDialog({
  competitionId,
  isOpen,
  onClose,
}: InviteMemberDialogProps) {
  const [selectedUserId, setSelectedUserId] = useState<number | null>(null);
  const [role, setRole] = useState<CompetitionRole>("forecaster");
  const [popoverOpen, setPopoverOpen] = useState(false);
  // The list is read when the dialog opens (E10); a member added or removed
  // elsewhere invalidates it, so reopening never shows a stale one.
  const eligible = useEligibleMembers(competitionId, { enabled: isOpen });
  const eligibleUsers: EligibleUser[] | null = eligible.data ?? null;
  const eligibleUsersError = eligible.error
    ? describeThrownError(eligible.error)
    : null;
  const isLoadingUsers = eligible.isFetching;

  const handleSuccess = () => {
    setSelectedUserId(null);
    setRole("forecaster");
    onClose();
  };

  const addMemberAction = useServerAction(addCompetitionMemberById, {
    successMessage: "Member added successfully",
    invalidates: addCompetitionMemberByIdInvalidates,
    onSuccess: handleSuccess,
  });

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (selectedUserId === null) return;

    await addMemberAction.execute({
      competition_id: competitionId,
      member: { user_id: selectedUserId, role },
    });
  };

  const handleClose = () => {
    if (!addMemberAction.isLoading) {
      setSelectedUserId(null);
      setRole("forecaster");
      setPopoverOpen(false);
      onClose();
    }
  };

  const selectedUser = eligibleUsers?.find((u) => u.id === selectedUserId);

  return (
    <Dialog open={isOpen} onOpenChange={handleClose}>
      <DialogContent className="sm:max-w-[425px]">
        <form onSubmit={handleSubmit}>
          <DialogHeader>
            <DialogTitle>Add Member</DialogTitle>
            <DialogDescription>
              Search for a user to add to this competition.
            </DialogDescription>
          </DialogHeader>

          <div className="hxf">
            <Field label="Who" labelId="invite-user">
              <Popover open={popoverOpen} onOpenChange={setPopoverOpen}>
                <PopoverTrigger asChild>
                  <button
                    type="button"
                    className="picker"
                    aria-labelledby="invite-user"
                    disabled={addMemberAction.isLoading}
                  >
                    {selectedUser ? (
                      <span>
                        {formatUserLabel(selectedUser)}
                        <TestMark userId={selectedUser.id} />
                      </span>
                    ) : (
                      <span className="none">Nobody chosen yet</span>
                    )}
                    <span className="car" aria-hidden="true">
                      ▾
                    </span>
                  </button>
                </PopoverTrigger>
                <PopoverContent className="w-[--radix-popover-trigger-width] p-0">
                  <Command>
                    <CommandInput placeholder="Search by name or username..." />
                    <CommandList>
                      {eligibleUsersError ? (
                        <div className="riso-cmd-empty py-6 text-center text-sm">
                          {eligibleUsersError}
                        </div>
                      ) : isLoadingUsers ? (
                        <div className="flex items-center justify-center py-6">
                          <Spinner className="h-4 w-4" />
                        </div>
                      ) : (
                        <>
                          <CommandEmpty>No users found.</CommandEmpty>
                          <CommandGroup>
                            {(eligibleUsers ?? []).map((user) => (
                              <CommandItem
                                key={user.id}
                                value={formatUserLabel(user)}
                                onSelect={() => {
                                  setSelectedUserId(
                                    user.id === selectedUserId ? null : user.id,
                                  );
                                  setPopoverOpen(false);
                                }}
                              >
                                <Check
                                  className={cn(
                                    "mr-2 h-4 w-4",
                                    selectedUserId === user.id
                                      ? "opacity-100"
                                      : "opacity-0",
                                  )}
                                />
                                {formatUserLabel(user)}
                                <TestMark userId={user.id} />
                              </CommandItem>
                            ))}
                          </CommandGroup>
                        </>
                      )}
                    </CommandList>
                  </Command>
                </PopoverContent>
              </Popover>
            </Field>

            <Field label="Role" labelId="invite-role">
              <div
                className="choose"
                role="radiogroup"
                aria-labelledby="invite-role"
              >
                <label htmlFor="forecaster">
                  <input
                    type="radio"
                    id="forecaster"
                    name="role"
                    value="forecaster"
                    checked={role === "forecaster"}
                    onChange={(e) => setRole(e.target.value as CompetitionRole)}
                    disabled={addMemberAction.isLoading}
                  />
                  <span>
                    <span className="who">Forecaster</span>
                    <span className="what">
                      {" "}
                      — can forecast, and read the field
                    </span>
                  </span>
                </label>
                <label htmlFor="admin">
                  <input
                    type="radio"
                    id="admin"
                    name="role"
                    value="admin"
                    checked={role === "admin"}
                    onChange={(e) => setRole(e.target.value as CompetitionRole)}
                    disabled={addMemberAction.isLoading}
                  />
                  <span>
                    <span className="who">Admin</span>
                    <span className="what">
                      {" "}
                      — all of that, plus props and the roster
                    </span>
                  </span>
                </label>
              </div>
            </Field>
          </div>

          <DialogFooter className="hxf">
            <button
              type="button"
              className="quit"
              onClick={handleClose}
              disabled={addMemberAction.isLoading}
            >
              Cancel
            </button>
            <button
              type="submit"
              className="submit"
              disabled={addMemberAction.isLoading || selectedUserId === null}
            >
              {addMemberAction.isLoading ? "Adding…" : "Add member"}
              <span className="arrow" aria-hidden="true">
                →
              </span>
            </button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

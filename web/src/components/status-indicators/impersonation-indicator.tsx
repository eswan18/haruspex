import { useStopImpersonation } from "@/api/hooks/session";
import { toast } from "@/hooks/use-toast";
import { useRouter } from "@/lib/navigation";
import { StatusIndicator } from "./status-indicator";

interface ImpersonationIndicatorProps {
  impersonatedName: string;
}

export function ImpersonationIndicator({
  impersonatedName,
}: ImpersonationIndicatorProps) {
  const router = useRouter();
  // E53. The mutation re-reads the session and resets every cached query
  // before it resolves, which is what `router.refresh()` did here.
  const { mutateAsync: stopImpersonation, isPending: isLoading } =
    useStopImpersonation();

  const handleStopImpersonation = async () => {
    try {
      await stopImpersonation();
      router.push("/admin/users");
    } catch (error) {
      console.error("Failed to stop impersonation:", error);
      toast({
        title: "Error",
        description: "Failed to stop impersonation. Please try again.",
        variant: "destructive",
      });
    }
  };

  return (
    <StatusIndicator variant="warning">
      <div className="flex items-center justify-center gap-3">
        <span>
          Viewing as <strong>{impersonatedName}</strong>
        </span>
        <button
          type="button"
          className="riso-banner-act"
          onClick={handleStopImpersonation}
          disabled={isLoading}
        >
          {isLoading ? "Stopping…" : "Stop impersonating"}
        </button>
      </div>
    </StatusIndicator>
  );
}

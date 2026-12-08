import { MarkdownRenderer } from "@/components/markdown";
import "./benchmarks.css";

export function BenchmarkDescription({ text }: { text: string }) {
  if (!text.trim()) return null;
  return (
    <div className="bench-description">
      <MarkdownRenderer>{text}</MarkdownRenderer>
    </div>
  );
}

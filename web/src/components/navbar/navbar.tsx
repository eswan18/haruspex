"use client";

import React, { useState, useEffect } from "react";
import { Link as RouterLink } from "react-router";
import {
  NavigationMenu,
  NavigationMenuItem,
  NavigationMenuLink,
  NavigationMenuList,
} from "@/components/ui/navigation-menu";

import { BugReportButton } from "@/components/bug-report/bug-report-button";
import ThemeToggle from "./theme-toggle";
import { UserStatus } from "./user-status";
import Link from "@/components/link";
import { Button } from "@/components/ui/button";
import {
  Activity,
  BarChartHorizontal,
  Flag,
  Medal,
  Megaphone,
  MessageCircle,
  Target,
  User2,
  Users,
  Menu,
} from "lucide-react";
import {
  Sheet,
  SheetContent,
  SheetHeader,
  SheetTitle,
  SheetTrigger,
  SheetClose,
} from "@/components/ui/sheet";
import { useCurrentUser } from "@/hooks/useCurrentUser";
import { useFeatureFlag } from "@/hooks/useFeatureFlag";
import { useCompetitions } from "@/api/hooks/competitions";
import type { CompetitionWithRole as Competition } from "@/api/types.gen";
import { getCompetitionStatusFromObject } from "@/lib/competition-status";
import { NavLink, NavLinkGroup, NavLinkSection } from "./nav-types";
import { DropdownNavbarItem } from "./dropdown-navbar-item";
import { MobileDropdownItem } from "./mobile-dropdown-item";
import { Wordmark } from "./wordmark";

export default function NavBar() {
  const { user, isLoading } = useCurrentUser();
  const { enabled: personalProps } = useFeatureFlag("personal-props");
  const [isMobileMenuOpen, setIsMobileMenuOpen] = useState(false);
  const [expandedGroups, setExpandedGroups] = useState<Set<string>>(new Set());

  // E1, once the reader is known. A load that fails (signed out, connection
  // dropped) leaves the menu without its Competitions group rather than
  // breaking the bar, as the old settled server-action call did.
  const competitionsQuery = useCompetitions({ enabled: !isLoading && !!user });
  const competitionsError = competitionsQuery.error;
  useEffect(() => {
    if (competitionsError) {
      console.warn("Failed to load competitions:", competitionsError.message);
    }
  }, [competitionsError]);

  // The API does not hide upcoming competitions; that is a display rule
  // (non-admins only see non-upcoming competitions).
  const allCompetitions = competitionsQuery.data ?? [];
  const competitions: Competition[] = user?.is_admin
    ? allCompetitions
    : allCompetitions.filter((comp) => {
        const status = getCompetitionStatusFromObject(comp);
        return status !== "upcoming";
      });

  useEffect(() => {
    if (!isMobileMenuOpen) return;
    const desktop = window.matchMedia("(min-width: 48rem)");
    const closeOnDesktop = (event: MediaQueryListEvent) => {
      if (event.matches) setIsMobileMenuOpen(false);
    };
    desktop.addEventListener("change", closeOnDesktop);
    return () => desktop.removeEventListener("change", closeOnDesktop);
  }, [isMobileMenuOpen]);

  const toggleGroup = (groupLabel: string) => {
    const newExpanded = new Set(expandedGroups);
    if (newExpanded.has(groupLabel)) {
      newExpanded.delete(groupLabel);
    } else {
      newExpanded.add(groupLabel);
    }
    setExpandedGroups(newExpanded);
  };

  const links: (NavLink | NavLinkGroup)[] = [];

  if (competitions.length > 0) {
    const privateComps = competitions.filter((c) => c.is_private);
    const publicComps = competitions.filter((c) => !c.is_private);
    const toNavLink = (competition: Competition): NavLink => ({
      href: `/competitions/${competition.id}`,
      label: competition.name,
      icon: <Medal size={16} />,
    });

    const sections: NavLinkSection[] = [];
    if (privateComps.length > 0) {
      sections.push({ heading: "Private", links: privateComps.map(toNavLink) });
    }
    if (publicComps.length > 0) {
      sections.push({ heading: "Public", links: publicComps.map(toNavLink) });
    }

    links.push({
      label: "Competitions",
      sections,
    });
  }

  // Personal props are behind a flag, so the way in only exists for the
  // readers who have it.
  if (user && personalProps) {
    links.push({
      href: "/props",
      label: "Your props",
      icon: <User2 size={16} />,
    });
  }

  if (user) {
    links.push({
      href: "/standalone/calibration",
      label: "Calibration",
      icon: <Target size={16} />,
    });
  }

  const adminLinks: NavLink[] = [
    { href: "/admin/users", label: "Users", icon: <Users size={16} /> },
    {
      href: "/admin/competitions",
      label: "Competitions",
      icon: <Medal size={16} />,
    },
    {
      href: "/admin/announcements",
      label: "Announcements",
      icon: <Megaphone size={16} />,
    },
    {
      href: "/admin/feature-flags",
      label: "Feature Flags",
      icon: <Flag size={16} />,
    },
    {
      href: "/admin/suggested-props",
      label: "Suggested Props",
      icon: <MessageCircle size={16} />,
    },
    {
      href: "/admin/stats",
      label: "Stats",
      icon: <Activity size={16} />,
    },
    {
      href: "/admin/forecast-progress",
      label: "Forecast Progress",
      icon: <BarChartHorizontal size={16} />,
    },
  ];

  if (user?.is_admin) {
    links.unshift({ label: "Admin", links: adminLinks });
  }

  function isLink(link: NavLink | NavLinkGroup): link is NavLink {
    return (link as NavLink).href !== undefined;
  }

  return (
    <nav className="riso-nav">
      <div className="flex h-14 w-full items-center justify-between px-4 md:h-16">
        {/* Desktop Navigation */}
        <div className="flex items-center justify-start">
          <Link
            href="/"
            aria-label="Haruspex home"
            className="inline-flex items-center py-1.5 pr-2"
          >
            <Wordmark />
          </Link>

          {user && (
            <div className="riso-navlinks hidden md:flex items-center space-x-1">
              <NavigationMenu>
                <NavigationMenuList>
                  {links.map((link) =>
                    isLink(link) ? (
                      <NavigationMenuItem key={link.href}>
                        {/* Was a bare anchor (a full page load under
                            Next too); the same <a>, routed in the client. */}
                        <NavigationMenuLink asChild className="riso-kicker">
                          <RouterLink to={link.href}>{link.label}</RouterLink>
                        </NavigationMenuLink>
                      </NavigationMenuItem>
                    ) : (
                      <DropdownNavbarItem key={link.label} group={link} />
                    ),
                  )}
                </NavigationMenuList>
              </NavigationMenu>
            </div>
          )}
        </div>

        {user && (
          <Sheet open={isMobileMenuOpen} onOpenChange={setIsMobileMenuOpen}>
            <SheetTrigger asChild>
              <Button
                variant="ghost"
                size="icon"
                className="riso-icon-btn riso-mobile-menu"
              >
                <Menu aria-hidden="true" />
                Menu
              </Button>
            </SheetTrigger>
            <SheetContent
              side="left"
              aria-describedby={undefined}
              className="riso-surface w-[min(20rem,100%)] overflow-y-auto border-r-[3px]"
            >
              <SheetHeader>
                <SheetTitle className="sr-only">Navigation Menu</SheetTitle>
                <SheetClose asChild>
                  <Link
                    href="/"
                    aria-label="Haruspex home"
                    className="flex w-full items-center px-2 py-2"
                  >
                    <Wordmark />
                  </Link>
                </SheetClose>
              </SheetHeader>
              <div className="mt-6 space-y-2">
                {links.map((link) =>
                  isLink(link) ? (
                    <SheetClose asChild key={link.href}>
                      <Button asChild variant="ghost" className="riso-kicker h-12 w-full justify-start">
                        <Link href={link.href}>{link.label}</Link>
                      </Button>
                    </SheetClose>
                  ) : (
                    <MobileDropdownItem
                      key={link.label}
                      group={link}
                      isExpanded={expandedGroups.has(link.label)}
                      onToggle={() => toggleGroup(link.label)}
                    />
                  ),
                )}
              </div>
              <div className="riso-drawer-tools">
                <UserStatus label="Account" onNavigate={() => setIsMobileMenuOpen(false)} />
                <ThemeToggle />
                <BugReportButton user={user} />
              </div>
            </SheetContent>
          </Sheet>
        )}

        {/* Right side actions */}
        <div className={user ? "hidden items-center gap-3 md:flex" : "flex items-center gap-3"}>
          <UserStatus />
          {user && <BugReportButton user={user} />}
          <ThemeToggle />
        </div>
      </div>
    </nav>
  );
}

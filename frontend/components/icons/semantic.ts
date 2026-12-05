/*
 * Licensed to the Apache Software Foundation (ASF) under one or more
 * contributor license agreements.  See the NOTICE file distributed with
 * this work for additional information regarding copyright ownership.
 * The ASF licenses this file to You under the Apache License, Version 2.0
 * (the "License"); you may not use this file except in compliance with
 * the License.  You may obtain a copy of the License at
 *
 *    http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

import type {ComponentType} from 'react';
import {
  ArrowUpCircle,
  BellRing,
  CalendarClock,
  KeyRound,
  Layers,
  Package,
  Puzzle,
  ScanSearch,
  ScrollText,
  Server,
  Settings,
  SquareTerminal,
  Terminal,
  Users,
} from 'lucide-react';
import {
  AnimatedArrowUpCircleIcon,
  AnimatedBellRingIcon,
  AnimatedCalendarClockIcon,
  AnimatedKeyRoundIcon,
  AnimatedLayersIcon,
  AnimatedPackageIcon,
  AnimatedPuzzleIcon,
  AnimatedScanSearchIcon,
  AnimatedScrollTextIcon,
  AnimatedServerIcon,
  AnimatedSettingsIcon,
  AnimatedSquareTerminalIcon,
  AnimatedTerminalIcon,
  AnimatedUsersIcon,
} from '@/components/icons/animated';
import {STXMark} from '@/components/icons/brand';

export type ModuleIconKey =
  | 'dashboard'
  | 'workbench'
  | 'clusters'
  | 'hosts'
  | 'packages'
  | 'plugins'
  | 'monitoring'
  | 'diagnostics'
  | 'audit'
  | 'commands'
  | 'users'
  | 'tokens'
  | 'retention'
  | 'config'
  | 'selfUpgrade';

export type ModuleIconComponent = ComponentType<{className?: string}>;

export interface ModuleIconDefinition {
  icon: ModuleIconComponent;
  animatedIcon: ModuleIconComponent;
  iconTint: boolean;
}

export const MODULE_ICONS: Record<ModuleIconKey, ModuleIconDefinition> = {
  dashboard: {icon: STXMark, animatedIcon: STXMark, iconTint: false},
  workbench: {
    icon: SquareTerminal,
    animatedIcon: AnimatedSquareTerminalIcon,
    iconTint: true,
  },
  clusters: {icon: Layers, animatedIcon: AnimatedLayersIcon, iconTint: true},
  hosts: {icon: Server, animatedIcon: AnimatedServerIcon, iconTint: true},
  packages: {icon: Package, animatedIcon: AnimatedPackageIcon, iconTint: true},
  plugins: {icon: Puzzle, animatedIcon: AnimatedPuzzleIcon, iconTint: true},
  monitoring: {
    icon: BellRing,
    animatedIcon: AnimatedBellRingIcon,
    iconTint: true,
  },
  diagnostics: {
    icon: ScanSearch,
    animatedIcon: AnimatedScanSearchIcon,
    iconTint: true,
  },
  audit: {icon: ScrollText, animatedIcon: AnimatedScrollTextIcon, iconTint: true},
  commands: {icon: Terminal, animatedIcon: AnimatedTerminalIcon, iconTint: true},
  users: {icon: Users, animatedIcon: AnimatedUsersIcon, iconTint: true},
  tokens: {icon: KeyRound, animatedIcon: AnimatedKeyRoundIcon, iconTint: true},
  retention: {
    icon: CalendarClock,
    animatedIcon: AnimatedCalendarClockIcon,
    iconTint: true,
  },
  config: {icon: Settings, animatedIcon: AnimatedSettingsIcon, iconTint: true},
  selfUpgrade: {
    icon: ArrowUpCircle,
    animatedIcon: AnimatedArrowUpCircleIcon,
    iconTint: true,
  },
};

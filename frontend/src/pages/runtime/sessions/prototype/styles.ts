import { createStyles } from 'antd-style';

/** Agent 会话重设计原型的共享样式：浅色企业安全控制台、紧凑桌面工作台。 */
export const useWorkbenchStyles = createStyles(({ token, css }) => {
  const hairline = token.colorBorderSecondary;
  const surface = token.colorBgContainer;

  return {
    page: css`
      display: flex;
      flex-direction: column;
      gap: 12px;
      width: 100%;
      height: calc(100vh - 56px - 48px);
      min-height: 680px;
    `,
    filterCard: css`
      display: flex;
      flex-direction: column;
      gap: 10px;
      padding: 12px 14px;
      border: 1px solid ${hairline};
      border-radius: ${token.borderRadiusLG}px;
      background: ${surface};
    `,
    filterRow: css`
      display: flex;
      align-items: center;
      gap: 8px;
      flex-wrap: wrap;
    `,
    filterSpacer: css`
      flex: 1;
      min-width: 8px;
    `,
    summaryBar: css`
      display: flex;
      align-items: center;
      gap: 6px;
      flex-wrap: wrap;
    `,
    summaryTag: css`
      && {
        margin-inline-end: 0;
        padding: 2px 9px;
        border: 1px solid ${hairline};
        border-radius: 999px;
        color: ${token.colorTextSecondary};
        font-size: 12px;
        line-height: 20px;
        transition: background 160ms ease, border-color 160ms ease, color 160ms ease;
      }
      &&.ant-tag-checkable-checked {
        border-color: ${token.colorInfoBorder};
        background: ${token.colorInfoBg};
        color: ${token.colorInfoText};
      }
      @media (prefers-reduced-motion: reduce) {
        transition: none;
      }
    `,
    summaryCount: css`
      margin-inline-start: 4px;
      font-weight: 600;
      font-variant-numeric: tabular-nums;
    `,
    activeFilterBar: css`
      display: flex;
      align-items: center;
      gap: 6px;
      flex-wrap: wrap;
      min-height: 22px;
      padding-top: 2px;
      border-top: 1px dashed ${token.colorSplit};
      color: ${token.colorTextTertiary};
      font-size: 12px;
    `,
    main: css`
      display: grid;
      flex: 1;
      min-height: 0;
      grid-template-columns: 344px minmax(0, 1fr);
      gap: 12px;
    `,
    mainNarrow: css`
      grid-template-columns: minmax(0, 1fr);
    `,
    listPane: css`
      display: flex;
      flex-direction: column;
      min-width: 0;
      min-height: 0;
      overflow: hidden;
      border: 1px solid ${hairline};
      border-radius: ${token.borderRadiusLG}px;
      background: ${surface};
    `,
    listHead: css`
      display: flex;
      align-items: baseline;
      justify-content: space-between;
      gap: 8px;
      padding: 12px 14px 8px;
      border-bottom: 1px solid ${token.colorSplit};
      strong {
        color: ${token.colorTextHeading};
        font-size: 13px;
      }
      span {
        color: ${token.colorTextTertiary};
        font-size: 11px;
        font-variant-numeric: tabular-nums;
      }
    `,
    listScroll: css`
      flex: 1;
      min-height: 0;
      overflow: auto;
      padding: 4px 8px;
      scrollbar-width: thin;
    `,
    paginationBar: css`
      display: flex;
      justify-content: center;
      padding: 6px 8px 10px;
      border-top: 1px solid ${token.colorSplit};
    `,
    sessionRow: css`
      position: relative;
      display: flex;
      flex-direction: column;
      gap: 4px;
      width: 100%;
      margin: 2px 0;
      padding: 9px 10px 9px 12px;
      border: 1px solid transparent;
      border-radius: ${token.borderRadius}px;
      background: transparent;
      color: inherit;
      text-align: start;
      cursor: pointer;
      transition: background 120ms ease, border-color 120ms ease;
      &:hover {
        background: ${token.colorFillQuaternary};
      }
      &:focus-visible {
        outline: 2px solid ${token.colorInfo};
        outline-offset: -2px;
      }
      &::before {
        position: absolute;
        top: 8px;
        bottom: 8px;
        left: 3px;
        width: 2px;
        border-radius: 2px;
        background: transparent;
        content: '';
      }
      @media (prefers-reduced-motion: reduce) {
        transition: none;
      }
    `,
    sessionRowSelected: css`
      border-color: ${token.colorInfoBorder};
      background: ${token.colorInfoBg};
      &:hover {
        background: ${token.colorInfoBg};
      }
      &::before {
        background: ${token.colorInfo};
      }
    `,
    rowHead: css`
      display: flex;
      align-items: baseline;
      gap: 8px;
      min-width: 0;
    `,
    rowTitle: css`
      flex: 1;
      min-width: 0;
      overflow: hidden;
      color: ${token.colorText};
      font-size: 13px;
      font-weight: 600;
      line-height: 20px;
      text-overflow: ellipsis;
      white-space: nowrap;
    `,
    rowTime: css`
      flex: none;
      color: ${token.colorTextTertiary};
      font-size: 11px;
      font-variant-numeric: tabular-nums;
    `,
    rowMeta: css`
      display: flex;
      align-items: center;
      gap: 6px;
      min-width: 0;
      overflow: hidden;
      color: ${token.colorTextSecondary};
      font-size: 11px;
      white-space: nowrap;
    `,
    rowMetaText: css`
      overflow: hidden;
      text-overflow: ellipsis;
    `,
    rowFoot: css`
      display: flex;
      align-items: center;
      gap: 4px;
      flex-wrap: wrap;
      min-height: 20px;
      color: ${token.colorTextTertiary};
      font-size: 11px;
    `,
    dot: css`
      flex: none;
      width: 6px;
      height: 6px;
      border-radius: 50%;
      background: ${token.colorTextQuaternary};
    `,
    dotActive: css`
      background: ${token.colorInfo};
      box-shadow: 0 0 0 3px ${token.colorInfoBg};
    `,
    dotEnded: css`
      background: ${token.colorSuccess};
    `,
    dotWarn: css`
      background: ${token.colorWarning};
      box-shadow: 0 0 0 3px ${token.colorWarningBg};
    `,
    detailPane: css`
      display: flex;
      flex-direction: column;
      min-width: 0;
      min-height: 0;
      overflow: hidden;
      border: 1px solid ${hairline};
      border-radius: ${token.borderRadiusLG}px;
      background: ${surface};
    `,
    detailHeader: css`
      flex: none;
      padding: 14px 18px 10px;
      border-bottom: 1px solid ${token.colorSplit};
    `,
    headerTop: css`
      display: flex;
      align-items: flex-start;
      justify-content: space-between;
      gap: 12px;
    `,
    headerMain: css`
      min-width: 0;
    `,
    title: css`
      margin: 0;
      color: ${token.colorTextHeading};
      font-size: 18px;
      font-weight: 600;
      line-height: 26px;
      word-break: break-word;
    `,
    headerTags: css`
      display: flex;
      align-items: center;
      gap: 6px;
      flex-wrap: wrap;
      margin-top: 4px;
    `,
    headerMeta: css`
      display: flex;
      align-items: center;
      gap: 8px;
      flex-wrap: wrap;
      margin-top: 8px;
      color: ${token.colorTextSecondary};
      font-size: 12px;
      line-height: 20px;
      font-variant-numeric: tabular-nums;
    `,
    metaSep: css`
      color: ${token.colorTextQuaternary};
    `,
    headerActions: css`
      display: flex;
      align-items: center;
      gap: 8px;
      flex: none;
    `,
    tabsFill: css`
      display: flex;
      flex: 1;
      min-height: 0;
      flex-direction: column;
      padding: 0 18px 12px;
      .ant-tabs {
        display: flex;
        flex: 1;
        min-height: 0;
        flex-direction: column;
      }
      .ant-tabs-nav {
        flex: none;
        margin: 0;
      }
      .ant-tabs-ink-bar {
        background: ${token.colorInfo};
      }
      .ant-tabs-tab-active .ant-tabs-tab-btn {
        color: ${token.colorInfo};
      }
      .ant-tabs-body-holder {
        flex: 1;
        min-height: 0;
        overflow: auto;
        scrollbar-width: thin;
      }
      .ant-tabs-body {
        height: auto;
      }
    `,
    tabLabel: css`
      display: inline-flex;
      align-items: center;
      gap: 6px;
    `,
    tabCount: css`
      display: inline-flex;
      min-width: 18px;
      height: 18px;
      align-items: center;
      justify-content: center;
      padding: 0 5px;
      border-radius: 9px;
      background: ${token.colorFillTertiary};
      color: ${token.colorTextSecondary};
      font-size: 10px;
      font-variant-numeric: tabular-nums;
    `,
    tabCountRisk: css`
      background: ${token.colorWarningBg};
      color: ${token.colorWarningText};
    `,
    detailBody: css`
      display: flex;
      flex-direction: column;
      gap: 12px;
      padding-top: 12px;
    `,
    placeholder: css`
      display: grid;
      flex: 1;
      place-items: center;
      padding: 40px;
    `,
    progressLine: css`
      position: relative;
      height: 2px;
      overflow: hidden;
      flex: none;
      background: ${token.colorInfoBorder};
      &::after {
        position: absolute;
        inset: 0;
        width: 38%;
        background: ${token.colorInfo};
        content: '';
        animation: session-redesign-progress 1.1s ease-in-out infinite;
      }
      @keyframes session-redesign-progress {
        0% {
          transform: translateX(-100%);
        }
        100% {
          transform: translateX(350%);
        }
      }
      @media (prefers-reduced-motion: reduce) {
        &::after {
          animation: none;
          width: 100%;
        }
      }
    `,
    eventNode: css`
      display: block;
      width: 100%;
      padding: 8px 10px;
      border: 1px solid ${hairline};
      border-radius: ${token.borderRadius}px;
      background: ${surface};
      color: inherit;
      text-align: start;
      transition: border-color 120ms ease, box-shadow 120ms ease,
        background 120ms ease;
      &:hover {
        border-color: ${token.colorInfoBorder};
        box-shadow: ${token.boxShadowTertiary};
      }
      @media (prefers-reduced-motion: reduce) {
        transition: none;
      }
    `,
    nodeButton: css`
      display: block;
      width: 100%;
      padding: 0;
      border: 0;
      background: transparent;
      color: inherit;
      font: inherit;
      text-align: start;
      cursor: pointer;
      &:focus-visible {
        border-radius: ${token.borderRadius}px;
        outline: 2px solid ${token.colorInfo};
        outline-offset: 2px;
      }
    `,
    eventNodeRisk: css`
      border-color: ${token.colorWarningBorder};
      background: ${token.colorWarningBg};
      &:hover {
        border-color: ${token.colorWarning};
      }
    `,
    eventNodeBlocked: css`
      border-color: ${token.colorErrorBorder};
      background: ${token.colorErrorBg};
      &:hover {
        border-color: ${token.colorError};
      }
    `,
    nodeHead: css`
      display: flex;
      align-items: center;
      gap: 6px;
      min-width: 0;
      color: ${token.colorText};
      font-size: 12px;
      font-weight: 600;
    `,
    nodeIcon: css`
      display: inline-flex;
      flex: none;
      color: ${token.colorTextSecondary};
      font-size: 13px;
    `,
    nodeTime: css`
      margin-inline-start: auto;
      color: ${token.colorTextTertiary};
      font-size: 11px;
      font-weight: 400;
      font-variant-numeric: tabular-nums;
    `,
    nodeSummary: css`
      margin-top: 3px;
      color: ${token.colorTextSecondary};
      font-size: 12px;
      line-height: 18px;
      word-break: break-word;
    `,
    nodeFoot: css`
      display: flex;
      align-items: center;
      gap: 6px;
      flex-wrap: wrap;
      margin-top: 5px;
      color: ${token.colorTextTertiary};
      font-size: 11px;
    `,
    mono: css`
      font-family: ui-monospace, SFMono-Regular, 'SF Mono', Menlo, monospace;
      font-size: 11px;
    `,
    highlight: css`
      animation: session-redesign-highlight 2.2s ease-out;
      @keyframes session-redesign-highlight {
        0% {
          box-shadow: 0 0 0 3px ${token.colorWarning};
          background: ${token.colorWarningBg};
        }
        70% {
          box-shadow: 0 0 0 3px ${token.colorWarningBg};
        }
        100% {
          box-shadow: 0 0 0 0 transparent;
        }
      }
      @media (prefers-reduced-motion: reduce) {
        animation: none;
        box-shadow: 0 0 0 2px ${token.colorWarningBorder};
      }
    `,
    judgmentCard: css`
      padding: 10px 12px;
      border: 1px solid ${token.colorWarningBorder};
      border-radius: ${token.borderRadius}px;
      background: ${token.colorWarningBg};
    `,
    judgmentCardHigh: css`
      border-color: ${token.colorErrorBorder};
      background: ${token.colorErrorBg};
    `,
    evidenceLinks: css`
      display: flex;
      align-items: center;
      gap: 6px;
      flex-wrap: wrap;
      margin-top: 6px;
    `,
    evidenceLink: css`
      && {
        height: 20px;
        padding: 0 6px;
        font-size: 11px;
      }
    `,
    flow: css`
      display: flex;
      align-items: center;
      gap: 6px;
      flex-wrap: wrap;
      margin-top: 7px;
      color: ${token.colorTextSecondary};
      font-size: 12px;
    `,
    flowStep: css`
      display: inline-flex;
      align-items: center;
      gap: 4px;
      padding: 2px 6px;
      border-radius: 4px;
      background: ${token.colorFillQuaternary};
      color: ${token.colorText};
      font-size: 11px;
    `,
    flowStepOk: css`
      background: ${token.colorSuccessBg};
      color: ${token.colorSuccessText};
    `,
    flowStepPending: css`
      background: ${token.colorWarningBg};
      color: ${token.colorWarningText};
    `,
    flowStepBlocked: css`
      background: ${token.colorErrorBg};
      color: ${token.colorErrorText};
    `,
    flowArrow: css`
      color: ${token.colorTextQuaternary};
      font-size: 11px;
    `,
    turnHeader: css`
      display: flex;
      align-items: center;
      gap: 8px;
      min-width: 0;
      flex-wrap: wrap;
    `,
    turnPrompt: css`
      min-width: 0;
      overflow: hidden;
      color: ${token.colorText};
      font-size: 12px;
      text-overflow: ellipsis;
      white-space: nowrap;
    `,
    turnMeta: css`
      color: ${token.colorTextTertiary};
      font-size: 11px;
      font-variant-numeric: tabular-nums;
    `,
    telemetryCollapse: css`
      margin-top: 4px;
      .ant-collapse-header {
        padding: 4px 0 !important;
        color: ${token.colorTextTertiary} !important;
        font-size: 11px;
      }
      .ant-collapse-content-box {
        padding: 0 0 4px 18px !important;
      }
    `,
    terminalListRow: css`
      display: flex;
      flex-direction: column;
      gap: 3px;
      width: 100%;
      margin: 2px 0;
      padding: 9px 10px;
      border: 1px solid transparent;
      border-radius: ${token.borderRadius}px;
      background: transparent;
      color: inherit;
      text-align: start;
      cursor: pointer;
      &:hover {
        background: ${token.colorFillQuaternary};
      }
      &:focus-visible {
        outline: 2px solid ${token.colorInfo};
        outline-offset: -2px;
      }
    `,
    terminalRowSelected: css`
      border-color: ${token.colorInfoBorder};
      background: ${token.colorInfoBg};
    `,
    terminalHead: css`
      display: flex;
      align-items: center;
      gap: 6px;
      font-size: 13px;
      font-weight: 600;
    `,
    terminalDetail: css`
      display: flex;
      flex-direction: column;
      gap: 14px;
      padding: 16px 18px;
      overflow: auto;
    `,
    terminalAgent: css`
      padding: 12px 14px;
      border: 1px solid ${hairline};
      border-radius: ${token.borderRadiusLG}px;
    `,
    terminalAgentHead: css`
      display: flex;
      align-items: center;
      gap: 8px;
      margin-bottom: 8px;
    `,
    terminalSessionRow: css`
      display: flex;
      align-items: center;
      gap: 8px;
      width: 100%;
      padding: 8px 6px;
      border: 0;
      border-top: 1px solid ${token.colorSplit};
      background: transparent;
      color: inherit;
      text-align: start;
      cursor: pointer;
      &:hover {
        background: ${token.colorFillQuaternary};
      }
    `,
    terminalSessionTitle: css`
      flex: 1;
      min-width: 0;
      overflow: hidden;
      font-size: 12px;
      text-overflow: ellipsis;
      white-space: nowrap;
    `,
    alertStack: css`
      display: flex;
      flex-direction: column;
      gap: 8px;
    `,
    graphWrap: css`
      min-height: 460px;
      .trace-canvas__toolbar,
      .trace-canvas__alert,
      .trace-canvas > .ant-typography {
        display: none;
      }
      .trace-canvas__flow {
        height: clamp(420px, 56vh, 660px);
        border-color: ${hairline};
        border-radius: ${token.borderRadius}px;
      }
    `,
    graphCanvas: css`
      flex: 1;
      min-height: 420px;
      overflow: hidden;
      border: 1px solid ${token.colorSplit};
      border-radius: ${token.borderRadius}px;
    `,
    coverageSummary: css`
      display: grid;
      grid-template-columns: repeat(auto-fit, minmax(150px, 1fr));
      gap: 8px;
    `,
    coverageStat: css`
      padding: 10px 12px;
      border: 1px solid ${hairline};
      border-radius: ${token.borderRadius}px;
      background: ${token.colorFillQuaternary};
    `,
    coverageStatLabel: css`
      color: ${token.colorTextTertiary};
      font-size: 11px;
    `,
    coverageStatValue: css`
      margin-top: 2px;
      color: ${token.colorTextHeading};
      font-size: 18px;
      font-weight: 600;
      font-variant-numeric: tabular-nums;
    `,
    drawerJson: css`
      max-height: 340px;
      margin: 0;
      padding: 10px 12px;
      overflow: auto;
      border: 1px solid ${token.colorSplit};
      border-radius: ${token.borderRadius}px;
      background: ${token.colorFillQuaternary};
      color: ${token.colorTextSecondary};
      font-family: ui-monospace, SFMono-Regular, 'SF Mono', Menlo, monospace;
      font-size: 11px;
      line-height: 17px;
      white-space: pre-wrap;
      word-break: break-word;
    `,
  };
});

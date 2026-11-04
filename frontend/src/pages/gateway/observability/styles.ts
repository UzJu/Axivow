import { createStyles } from 'antd-style';

export const useObservabilityStyles = createStyles(({ token, css }) => ({
  actionLabel: css`
    font-size: 12px;
    color: ${token.colorTextSecondary};
  `,
  toolbar: css`
    display: flex;
    align-items: center;
    gap: 10px;
    flex-wrap: wrap;
  `,
  queryNote: css`
    display: flex;
    align-items: center;
    gap: 10px;
    flex-wrap: wrap;
    background: ${token.colorFillQuaternary};
    border: 1px solid ${token.colorSplit};
    border-radius: ${token.borderRadius}px;
    padding: 8px 12px;
    font-size: 12px;
    color: ${token.colorTextSecondary};
  `,
  sep: css`
    color: ${token.colorTextQuaternary};
  `,
  spacer: css`
    flex: 1;
  `,
  traceLayout: css`
    display: grid;
    gap: 16px;
    grid-template-columns: 400px minmax(0, 1fr);
    align-items: start;
    @media (max-width: 1200px) {
      grid-template-columns: minmax(0, 1fr);
    }
  `,
  traceListHead: css`
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 12px 16px;
    border-bottom: 1px solid ${token.colorSplit};
    color: ${token.colorTextTertiary};
    font-size: 12px;
  `,
  listBody: css`
    min-height: 280px;
  `,
  sessionLabel: css`
    padding: 8px 16px;
    border-bottom: 1px solid ${token.colorSplit};
    background: ${token.colorFillQuaternary};
    color: ${token.colorTextTertiary};
    font-family: ${token.fontFamilyCode};
    font-size: 11.5px;
    line-height: 18px;
  `,
  traceRow: css`
    display: flex;
    flex-direction: column;
    gap: 4px;
    padding: 12px 16px;
    border-bottom: 1px solid ${token.colorSplit};
    cursor: pointer;
    transition: background-color 0.15s ease;
    &:hover {
      background: ${token.colorFillQuaternary};
    }
  `,
  traceRowActive: css`
    background: ${token.colorPrimaryBg};
    box-shadow: inset 2px 0 0 ${token.colorPrimary};
    &:hover {
      background: ${token.colorPrimaryBg};
    }
  `,
  traceRowTop: css`
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
  `,
  traceRowTitle: css`
    font-size: 13px;
    font-weight: 500;
    color: ${token.colorText};
  `,
  traceRowMeta: css`
    display: flex;
    gap: 10px;
    flex-wrap: wrap;
    font-size: 11.5px;
    color: ${token.colorTextTertiary};
    font-variant-numeric: tabular-nums;
  `,
  pager: css`
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
    margin-top: 0;
    padding: 12px 16px;
    border-top: 1px solid ${token.colorSplit};
  `,
  pagerTotal: css`
    margin-right: auto;
    color: ${token.colorTextTertiary};
    font-size: 11.5px;
    white-space: nowrap;
  `,
  pagerNote: css`
    padding: 0 16px 12px;
    font-size: 11.5px;
    color: ${token.colorTextTertiary};
    line-height: 18px;
  `,
  muted: css`
    font-size: 12px;
    color: ${token.colorTextTertiary};
  `,
  detailHead: css`
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    gap: 12px;
    margin-bottom: 8px;
  `,
  detailHeadMain: css`
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 6px;
  `,
  traceId: css`
    font-family: ${token.fontFamilyCode};
    font-size: 14px;
    font-weight: 600;
    color: ${token.colorText};
    word-break: break-all;
  `,
  detailMeta: css`
    display: flex;
    align-items: center;
    gap: 6px;
    flex-wrap: wrap;
    font-size: 12px;
    color: ${token.colorTextSecondary};
  `,
  mono: css`
    font-family: ${token.fontFamilyCode};
    font-size: 12px;
  `,
  detailStats: css`
    flex: none;
    text-align: right;
    font-size: 12px;
    line-height: 1.6;
    color: ${token.colorTextTertiary};
  `,
  latency: css`
    font-size: 20px;
    font-weight: 600;
    color: ${token.colorText};
    font-variant-numeric: tabular-nums;
  `,
  panelTitle: css`
    margin: 0 0 12px;
    font-size: 13px;
    font-weight: 600;
    color: ${token.colorTextSecondary};
  `,
  waterfall: css`
    display: flex;
    flex-direction: column;
    gap: 8px;
  `,
  wfRow: css`
    display: flex;
    align-items: center;
    gap: 10px;
    font-size: 12px;
  `,
  wfName: css`
    width: 88px;
    flex: none;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    color: ${token.colorTextSecondary};
  `,
  wfTrack: css`
    position: relative;
    flex: 1;
    height: 18px;
    overflow: hidden;
    background: ${token.colorFillQuaternary};
    border-radius: ${token.borderRadiusSM}px;
  `,
  wfBar: css`
    position: absolute;
    top: 0;
    bottom: 0;
    min-width: 2px;
    border-radius: ${token.borderRadiusSM}px;
  `,
  wfTime: css`
    width: 64px;
    flex: none;
    text-align: right;
    color: ${token.colorTextTertiary};
    font-variant-numeric: tabular-nums;
  `,
  detailEmpty: css`
    padding: 80px 0;
    text-align: center;
    font-size: 13px;
    color: ${token.colorTextTertiary};
  `,
  center: css`
    text-align: center;
    padding-bottom: 20px;
  `,
}));

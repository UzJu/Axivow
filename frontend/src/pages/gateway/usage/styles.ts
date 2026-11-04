import { createStyles } from 'antd-style';

const BAR_COLORS = [
  '#1677ff',
  '#722ed1',
  '#13c2c2',
  '#faad14',
  '#eb2f96',
  '#52c41a',
];

export function barColor(index: number): string {
  return BAR_COLORS[index % BAR_COLORS.length];
}

export const useUsageStyles = createStyles(({ token, css }) => ({
  bars: css`
    display: flex;
    flex-direction: column;
    gap: 12px;
    padding-top: 4px;
  `,
  barRow: css`
    display: grid;
    grid-template-columns: minmax(120px, 1.2fr) minmax(0, 2fr) minmax(140px, auto);
    align-items: center;
    gap: 12px;
    @media (max-width: 768px) {
      grid-template-columns: 1fr;
      gap: 6px;
    }
  `,
  barName: css`
    font-family: ${token.fontFamilyCode};
    font-size: 13px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  `,
  barTrack: css`
    height: 10px;
    border-radius: 999px;
    background: ${token.colorFillQuaternary};
    overflow: hidden;
  `,
  barFill: css`
    height: 100%;
    border-radius: 999px;
    transition: width 0.3s ease;
  `,
  legend: css`
    display: flex;
    gap: 16px;
    margin-top: 8px;
    font-size: 12px;
    color: ${token.colorTextSecondary};
  `,
  legendDot: css`
    display: inline-block;
    width: 8px;
    height: 8px;
    margin-right: 6px;
    border-radius: 2px;
    vertical-align: middle;
  `,
  legendMuted: css`
    color: ${token.colorTextTertiary};
  `,
  barValue: css`
    font-size: 12px;
    color: ${token.colorTextSecondary};
    text-align: right;
    white-space: nowrap;
    font-variant-numeric: tabular-nums;
    @media (max-width: 768px) {
      text-align: left;
    }
  `,
  healthRow: css`
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    padding: 10px 0;
    border-bottom: 1px solid ${token.colorSplit};
    &:last-child {
      border-bottom: none;
    }
  `,
  healthLabel: css`
    font-size: 13px;
    color: ${token.colorTextSecondary};
  `,
  healthValue: css`
    display: flex;
    align-items: center;
    gap: 8px;
    font-size: 13px;
  `,
  muted: css`
    font-size: 12px;
    color: ${token.colorTextTertiary};
  `,
  note: css`
    margin-top: 16px;
    padding: 10px 12px;
    border-radius: ${token.borderRadius}px;
    background: ${token.colorFillQuaternary};
    color: ${token.colorTextSecondary};
    font-size: 12.5px;
    line-height: 20px;
  `,
  loading: css`
    padding: 48px 0;
    text-align: center;
  `,
}));

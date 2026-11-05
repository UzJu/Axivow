import { createStyles } from 'antd-style';

export const useGatewayStyles = createStyles(({ token, css }) => ({
  page: css`
    display: flex;
    flex-direction: column;
    gap: 16px;
    width: 100%;
    margin: 0;

    .ant-table {
      font-size: 13px;
    }
    .ant-table-thead > tr > th {
      background: ${token.colorFillQuaternary};
      color: ${token.colorTextSecondary};
      font-size: 12px;
      font-weight: 600;
    }
    .ant-table-tbody > tr > td {
      padding: 12px 16px;
      font-size: 13px;
    }
    .ant-tag {
      font-size: 12px;
      line-height: 20px;
    }
  `,
  pageHead: css`
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    gap: 16px;
    flex-wrap: wrap;
  `,
  pageTitle: css`
    margin: 0 0 4px;
    font-size: 20px;
    line-height: 28px;
    font-weight: 600;
    color: ${token.colorText};
  `,
  pageDesc: css`
    margin: 0;
    color: ${token.colorTextSecondary};
    font-size: 14px;
  `,
  actions: css`
    display: flex;
    gap: 8px;
    align-items: center;
    flex-wrap: wrap;
  `,
  statGrid: css`
    display: grid;
    gap: 16px;
    grid-template-columns: repeat(4, minmax(0, 1fr));
    @media (max-width: 1100px) {
      grid-template-columns: repeat(2, minmax(0, 1fr));
    }
  `,
  stat: css`
    background: ${token.colorBgContainer};
    border: 1px solid ${token.colorSplit};
    border-radius: ${token.borderRadiusLG}px;
    padding: 18px 20px;
  `,
  statLabel: css`
    color: ${token.colorTextSecondary};
    font-size: 13px;
    display: flex;
    align-items: center;
    gap: 6px;
  `,
  statValue: css`
    font-size: 26px;
    line-height: 34px;
    font-weight: 600;
    margin-top: 6px;
    font-variant-numeric: tabular-nums;
    color: ${token.colorText};
  `,
  statFoot: css`
    margin-top: 4px;
    color: ${token.colorTextTertiary};
    font-size: 12px;
  `,
  card: css`
    background: ${token.colorBgContainer};
    border: 1px solid ${token.colorSplit};
    border-radius: ${token.borderRadiusLG}px;
  `,
  cardBody: css`
    padding: 24px;
  `,
  cardHead: css`
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    gap: 12px;
    margin-bottom: 16px;
  `,
  cardTitle: css`
    font-size: 16px;
    font-weight: 600;
    line-height: 24px;
  `,
  cardDesc: css`
    color: ${token.colorTextTertiary};
    font-size: 12.5px;
    margin-top: 2px;
  `,
  splitLayout: css`
    display: grid;
    gap: 16px;
    grid-template-columns: minmax(0, 1fr) 380px;
    align-items: start;
    @media (max-width: 1200px) {
      grid-template-columns: minmax(0, 1fr);
    }
  `,
  tagDot: css`
    display: inline-block;
    width: 6px;
    height: 6px;
    margin-right: 6px;
    border-radius: 50%;
    vertical-align: middle;
  `,
  num: css`
    font-variant-numeric: tabular-nums;
  `,
  empty: css`
    padding: 56px 20px;
    text-align: center;
  `,
  emptyArt: css`
    display: grid;
    place-items: center;
    width: 64px;
    height: 64px;
    margin: 0 auto 14px;
    color: ${token.colorTextQuaternary};
    background: ${token.colorFillQuaternary};
    border: 1px solid ${token.colorSplit};
    border-radius: 16px;
    font-size: 26px;
  `,
  emptyTitle: css`
    margin: 0 0 4px;
    color: ${token.colorText};
    font-size: 15px;
    font-weight: 500;
    line-height: 24px;
  `,
  emptyDesc: css`
    margin: 0;
    color: ${token.colorTextTertiary};
    font-size: 13px;
  `,
  pager: css`
    display: flex;
    align-items: center;
    gap: 12px;
    flex-wrap: wrap;
    padding: 12px 16px;
    border-top: 1px solid ${token.colorSplit};
  `,
  pagerTotal: css`
    margin-right: auto;
    color: ${token.colorTextTertiary};
    font-size: 12px;
  `,
  pagerNote: css`
    padding: 0 16px 12px;
    color: ${token.colorTextTertiary};
    font-size: 11.5px;
    line-height: 18px;
  `,
  mono: css`
    font-family: ${token.fontFamilyCode};
    font-size: 12px;
  `,
  muted: css`
    color: ${token.colorTextTertiary};
    font-size: 12px;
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
  toolbar: css`
    display: flex;
    align-items: center;
    gap: 10px;
    flex-wrap: wrap;
  `,
  spacer: css`
    flex: 1;
  `,
}));

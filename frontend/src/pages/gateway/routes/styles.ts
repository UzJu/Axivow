import { createStyles } from 'antd-style';

export const useRoutesStyles = createStyles(({ token, css }) => ({
  providerHead: css`
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
  `,
  providerLabel: css`
    color: ${token.colorTextSecondary};
    font-size: 13px;
  `,
  providerGrid: css`
    display: grid;
    gap: 16px;
    grid-template-columns: repeat(3, minmax(0, 1fr));
    @media (max-width: 1100px) {
      grid-template-columns: repeat(2, minmax(0, 1fr));
    }
    @media (max-width: 720px) {
      grid-template-columns: minmax(0, 1fr);
    }
  `,
  providerCard: css`
    display: flex;
    align-items: flex-start;
    gap: 12px;
    min-width: 0;
    padding: 16px 18px;
    background: ${token.colorBgContainer};
    border: 1px solid ${token.colorSplit};
    border-radius: ${token.borderRadiusLG}px;
  `,
  providerLogo: css`
    display: flex;
    align-items: center;
    justify-content: center;
    flex: none;
    width: 36px;
    height: 36px;
    border-radius: 10px;
    color: #fff;
    font-size: 14px;
    font-weight: 600;
    line-height: 1;
  `,
  providerBody: css`
    display: flex;
    flex: 1;
    flex-direction: column;
    gap: 4px;
    min-width: 0;
  `,
  providerName: css`
    overflow: hidden;
    color: ${token.colorText};
    font-size: 14px;
    font-weight: 600;
    text-overflow: ellipsis;
    white-space: nowrap;
  `,
  providerMeta: css`
    color: ${token.colorTextTertiary};
    font-family: ${token.fontFamilyCode};
    font-size: 12px;
    word-break: break-all;
  `,
  providerFoot: css`
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    flex-wrap: wrap;
    margin-top: 4px;
  `,
  providerActions: css`
    display: flex;
    gap: 2px;
    flex-wrap: wrap;
  `,
  providerEmpty: css`
    padding: 8px 24px;
    background: ${token.colorBgContainer};
    border: 1px dashed ${token.colorBorderSecondary};
    border-radius: ${token.borderRadiusLG}px;
  `,
  host: css`
    color: ${token.colorText};
    font-family: ${token.fontFamilyCode};
    font-size: 12.5px;
    font-weight: 600;
    word-break: break-all;
  `,
  path: css`
    color: ${token.colorTextTertiary};
    font-family: ${token.fontFamilyCode};
    font-size: 12px;
    word-break: break-all;
  `,
  note: css`
    margin-top: 12px;
    padding-top: 12px;
    border-top: 1px solid ${token.colorSplit};
    color: ${token.colorTextTertiary};
    font-size: 12px;
    line-height: 20px;
  `,
  num: css`
    font-variant-numeric: tabular-nums;
  `,
}));

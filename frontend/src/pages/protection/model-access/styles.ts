import { createStyles } from 'antd-style';

/**
 * Model access control surfaces share one token-based stylesheet so the page,
 * both tables and the drawers stay visually consistent without a global Less
 * override.
 */
export const useModelAccessStyles = createStyles(({ token, css }) => ({
  page: css`
    display: flex;
    flex-direction: column;
    gap: 12px;
    padding-bottom: 24px;
  `,
  header: css`
    display: flex;
    align-items: flex-end;
    justify-content: space-between;
    gap: 16px;
    flex-wrap: wrap;
    padding: 4px 2px 0;

    @media (max-width: 760px) {
      align-items: flex-start;
    }
  `,
  headerMain: css`
    min-width: 280px;
    flex: 1;
  `,
  titleRow: css`
    display: flex;
    align-items: center;
    gap: 10px;
    flex-wrap: wrap;
  `,
  icon: css`
    display: grid;
    place-items: center;
    width: 38px;
    height: 38px;
    border-radius: 10px;
    color: ${token.colorPrimary};
    background: ${token.colorPrimaryBg};
    border: 1px solid ${token.colorPrimaryBorder};
    font-size: 20px;
    flex: none;
  `,
  subtitle: css`
    display: block;
    max-width: 880px;
    margin-top: 4px;
    color: ${token.colorTextSecondary};
    font-size: 13px;
    line-height: 1.65;
  `,
  meta: css`
    display: flex;
    align-items: center;
    gap: 12px;
    flex-wrap: wrap;
    margin-top: 8px;
    color: ${token.colorTextTertiary};
    font-size: 12px;
    font-variant-numeric: tabular-nums;
  `,
  version: css`
    font-family: ${token.fontFamilyCode};
    font-size: 11.5px;
  `,
  actions: css`
    display: flex;
    align-items: center;
    justify-content: flex-end;
    gap: 8px;
    flex-wrap: wrap;
  `,
  summary: css`
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 1px;
    overflow: hidden;
    background: ${token.colorBorderSecondary};
    border: 1px solid ${token.colorBorderSecondary};
    border-radius: ${token.borderRadiusLG}px;

    @media (max-width: 760px) {
      grid-template-columns: minmax(0, 1fr);
    }
  `,
  summaryItem: css`
    min-width: 0;
    padding: 12px 16px;
    background: ${token.colorBgContainer};
  `,
  summaryLabel: css`
    overflow: hidden;
    color: ${token.colorTextSecondary};
    font-size: 12px;
    line-height: 1.4;
    white-space: nowrap;
    text-overflow: ellipsis;
  `,
  summaryValueRow: css`
    display: flex;
    align-items: baseline;
    gap: 4px;
    min-height: 30px;
    margin-top: 2px;
  `,
  summaryValue: css`
    color: ${token.colorTextHeading};
    font-size: 24px;
    font-variant-numeric: tabular-nums;
    font-weight: 600;
    line-height: 1.2;
  `,
  summaryUnit: css`
    color: ${token.colorTextTertiary};
    font-size: 12px;
  `,
  summaryNote: css`
    overflow: hidden;
    margin-top: 2px;
    color: ${token.colorTextTertiary};
    font-size: 12px;
    white-space: nowrap;
    text-overflow: ellipsis;
  `,
  panel: css`
    padding: 0 16px 12px;
    background: ${token.colorBgContainer};
    border: 1px solid ${token.colorBorderSecondary};
    border-radius: ${token.borderRadiusLG}px;
  `,
  tabExtra: css`
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
    padding-bottom: 4px;
  `,
  check: css`
    max-width: 360px;
    overflow: hidden;
    font-size: 12px;
    text-overflow: ellipsis;
    white-space: nowrap;
  `,
  checkOk: css`
    color: ${token.colorSuccess};
  `,
  checkBad: css`
    color: ${token.colorError};
  `,
  toolbar: css`
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    gap: 12px;
    flex-wrap: wrap;
    padding: 12px 0;
  `,
  toolbarMain: css`
    min-width: 240px;
    flex: 1;
  `,
  toolbarTitle: css`
    color: ${token.colorTextHeading};
    font-size: 14px;
    font-weight: 600;
    line-height: 1.4;
  `,
  toolbarHint: css`
    max-width: 720px;
    margin-top: 2px;
    color: ${token.colorTextSecondary};
    font-size: 12px;
    line-height: 1.6;
  `,
  toolbarActions: css`
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  `,
  search: css`
    width: 280px;
    max-width: 100%;

    @media (max-width: 760px) {
      width: 100%;
    }
  `,
  pageSize: css`
    width: 108px;
  `,
  mono: css`
    font-family: ${token.fontFamilyCode};
  `,
  address: css`
    display: flex;
    flex-direction: column;
    gap: 2px;
    min-width: 0;
  `,
  addressHost: css`
    display: inline-flex;
    align-items: center;
    gap: 6px;
    overflow: hidden;
    color: ${token.colorTextHeading};
    font-family: ${token.fontFamilyCode};
    font-size: 12.5px;
    line-height: 1.5;
    text-overflow: ellipsis;
    white-space: nowrap;
  `,
  addressAux: css`
    overflow: hidden;
    color: ${token.colorTextTertiary};
    font-size: 11.5px;
    line-height: 1.5;
    text-overflow: ellipsis;
    white-space: nowrap;
  `,
  link: css`
    color: inherit;
    cursor: pointer;
    border-radius: 4px;

    &:hover {
      color: ${token.colorPrimary};
    }

    &:focus-visible {
      outline: 2px solid ${token.colorPrimary};
      outline-offset: 2px;
    }
  `,
  tags: css`
    display: inline-flex;
    align-items: center;
    gap: 4px;
    flex-wrap: wrap;
  `,
  muted: css`
    color: ${token.colorTextTertiary};
    font-size: 12px;
  `,
  stack: css`
    display: flex;
    flex-direction: column;
    gap: 4px;
    min-width: 0;
  `,
  cellNote: css`
    color: ${token.colorTextTertiary};
    font-size: 11.5px;
    line-height: 1.5;
  `,
  rowClickable: css`
    cursor: pointer;
  `,
  empty: css`
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 8px;
    padding: 28px 16px;
    color: ${token.colorTextSecondary};
    text-align: center;
  `,
  emptyTitle: css`
    color: ${token.colorTextHeading};
    font-size: 13.5px;
    font-weight: 600;
  `,
  drawerTitle: css`
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
    font-size: 15px;
  `,
  drawerSection: css`
    display: flex;
    flex-direction: column;
    gap: 10px;
    margin-bottom: 22px;
  `,
  drawerSectionHead: css`
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    gap: 12px;
  `,
  drawerSectionTitle: css`
    color: ${token.colorTextHeading};
    font-size: 13.5px;
    font-weight: 600;
    line-height: 1.4;
  `,
  drawerHint: css`
    margin-top: 2px;
    color: ${token.colorTextTertiary};
    font-size: 12px;
    line-height: 1.6;
  `,
  fieldGrid: css`
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 14px 16px;

    @media (max-width: 760px) {
      grid-template-columns: minmax(0, 1fr);
    }
  `,
  fieldFull: css`
    grid-column: 1 / -1;
  `,
  fieldLabel: css`
    margin-bottom: 8px;
    color: ${token.colorText};
    font-size: ${token.fontSize}px;
  `,
  contextCard: css`
    padding: 12px 14px;
    background: ${token.colorFillQuaternary};
    border: 1px solid ${token.colorBorderSecondary};
    border-radius: ${token.borderRadiusLG}px;
  `,
  contextGrid: css`
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(160px, 1fr));
    gap: 10px 18px;
  `,
  contextLabel: css`
    color: ${token.colorTextTertiary};
    font-size: 11.5px;
    line-height: 1.4;
  `,
  contextValue: css`
    margin-top: 2px;
    overflow: hidden;
    color: ${token.colorText};
    font-size: 12.5px;
    line-height: 1.5;
    text-overflow: ellipsis;
    white-space: nowrap;
  `,
  sectionTitle: css`
    margin: 0;
    color: ${token.colorTextHeading};
    font-size: 13.5px;
    font-weight: 600;
  `,
  sectionHint: css`
    display: block;
    margin-top: 2px;
    color: ${token.colorTextTertiary};
    font-size: 12px;
    line-height: 1.6;
  `,
  footer: css`
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    flex-wrap: wrap;
  `,
  footerNote: css`
    margin: 0;
    color: ${token.colorTextTertiary};
    font-size: 12px;
    line-height: 1.6;
  `,
  publish: css`
    display: flex;
    flex-direction: column;
    gap: 14px;
  `,
  publishSummary: css`
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px 16px;
    color: ${token.colorTextSecondary};
    font-size: 12.5px;

    strong {
      color: ${token.colorTextHeading};
      font-variant-numeric: tabular-nums;
    }
  `,
  publishGroup: css`
    display: flex;
    flex-direction: column;
    gap: 8px;
  `,
  publishRadio: css`
    display: flex;
    align-items: flex-start;
    width: 100%;
    margin: 0;
    padding: 10px 12px;
    border: 1px solid ${token.colorBorderSecondary};
    border-radius: ${token.borderRadiusLG}px;
    transition: border-color 160ms ease, background-color 160ms ease;

    strong {
      display: block;
      color: ${token.colorTextHeading};
      font-size: 13px;
      font-weight: 600;
    }

    em {
      display: block;
      margin-top: 2px;
      color: ${token.colorTextSecondary};
      font-size: 12px;
      font-style: normal;
      line-height: 1.6;
    }

    @media (prefers-reduced-motion: reduce) {
      transition: none;
    }
  `,
  publishRadioActive: css`
    background: ${token.colorPrimaryBg};
    border-color: ${token.colorPrimary};
  `,
  diffList: css`
    display: flex;
    flex-direction: column;
    gap: 8px;
  `,
  diffItem: css`
    padding: 8px 10px;
    background: ${token.colorFillQuaternary};
    border: 1px solid ${token.colorBorderSecondary};
    border-radius: ${token.borderRadius}px;
  `,
  diffHead: css`
    display: flex;
    align-items: center;
    gap: 6px;
    flex-wrap: wrap;
    font-size: 12.5px;
  `,
  diffMeta: css`
    margin-top: 2px;
    color: ${token.colorTextTertiary};
    font-size: 11.5px;
    line-height: 1.5;
  `,
  settingsRow: css`
    display: grid;
    grid-template-columns: minmax(120px, 0.7fr) minmax(180px, 1fr);
    gap: 10px 16px;
    align-items: start;
    padding: 12px 14px;
    background: ${token.colorFillQuaternary};
    border: 1px solid ${token.colorBorderSecondary};
    border-radius: ${token.borderRadiusLG}px;

    @media (max-width: 760px) {
      grid-template-columns: minmax(0, 1fr);
    }
  `,
  settingsLabel: css`
    color: ${token.colorTextHeading};
    font-size: 12.5px;
    font-weight: 600;
    line-height: 1.5;
  `,
  settingsDesc: css`
    margin-top: 2px;
    color: ${token.colorTextTertiary};
    font-size: 11.5px;
    font-weight: 400;
    line-height: 1.6;
  `,
  layerStatus: css`
    display: flex;
    align-items: center;
    gap: 4px;
    flex-wrap: wrap;
  `,
  formHint: css`
    color: ${token.colorTextTertiary};
    font-size: 11.5px;
    line-height: 1.6;
  `,
  ruleList: css`
    display: flex;
    flex-direction: column;
    gap: 8px;
  `,
  radioScope: css`
    display: flex;
    flex-direction: column;
    gap: 8px;
  `,
  inlineField: css`
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  `,
}));

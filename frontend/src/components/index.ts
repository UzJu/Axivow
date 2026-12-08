/**
 * Axivow 共享组件统一出口
 * 集中导出可复用的布局组件与业务组件，页面统一从该入口引入，避免深路径耦合。
 */
/**
 * 布局组件
 */
import Footer from './Footer';
import { DocLink, LangDropdown, VersionDropdown } from './RightContent';
import { AvatarDropdown } from './RightContent/AvatarDropdown';

/**
 * 业务组件
 */
export { default as ArticleListContent } from './ArticleListContent';
export { default as AvatarList } from './AvatarList';
export { default as ErrorBoundary } from './ErrorBoundary';
export { default as OfflineBanner } from './OfflineBanner';
export { default as StandardFormRow } from './StandardFormRow';
export { default as TagSelect } from './TagSelect';

export { AvatarDropdown, DocLink, Footer, LangDropdown, VersionDropdown };

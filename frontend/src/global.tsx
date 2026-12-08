import '../tailwind.css';
import { removeBootPlaceholder } from './utils/bootPlaceholder';

// 启动占位挂在 body 上、位于 #root 之外，React 挂载不会清掉它。
// 占位由异步的 loading.js 注入，出现时机可能早于或晚于本模块执行；
// 移除逻辑同时观察内容和占位插入，不依赖脚本执行顺序。
removeBootPlaceholder();

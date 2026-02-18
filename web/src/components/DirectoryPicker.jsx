import { useState, useEffect } from 'react';

export default function DirectoryPicker({ onSelect, onCancel }) {
  const [currentPath, setCurrentPath] = useState('');
  const [dirs, setDirs] = useState([]);
  const [parent, setParent] = useState('');
  const [loading, setLoading] = useState(true);

  const fetchDir = async (path) => {
    setLoading(true);
    try {
      const url = path ? `/api/fs/list?path=${encodeURIComponent(path)}` : '/api/fs/list';
      const res = await fetch(url);
      const data = await res.json();
      if (res.ok) {
        setCurrentPath(data.current);
        setDirs(data.dirs || []);
        setParent(data.parent);
      }
    } catch (e) {
      console.error(e);
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    fetchDir('');
  }, []);

  return (
    <div className="fixed inset-0 bg-black/50 flex items-center justify-center z-50 p-4 backdrop-blur-sm">
      <div className="bg-white rounded-xl shadow-2xl max-w-lg w-full max-h-[80vh] flex flex-col">
        <div className="p-4 border-b flex justify-between items-center bg-gray-50 rounded-t-xl">
          <h3 className="font-bold text-gray-800">Select Directory</h3>
          <button onClick={onCancel} className="text-gray-400 hover:text-gray-600">
            ✕
          </button>
        </div>
        
        <div className="p-2 bg-gray-100 border-b flex items-center gap-2">
            <button 
                onClick={() => fetchDir(parent)} 
                disabled={!parent}
                className="px-2 py-1 bg-white border rounded shadow-sm text-sm disabled:opacity-50 hover:bg-gray-50"
            >
                ⬆ Up
            </button>
            <div className="flex-1 overflow-x-auto whitespace-nowrap text-sm font-mono text-gray-600 px-2 py-1">
                {currentPath}
            </div>
        </div>

        <div className="flex-1 overflow-y-auto p-2">
            {loading ? (
                <div className="text-center py-8 text-gray-500">Loading...</div>
            ) : (
                <ul className="space-y-1">
                    {dirs.map(d => (
                        <li key={d.path}>
                            <button 
                                onClick={() => fetchDir(d.path)}
                                className="w-full text-left px-3 py-2 hover:bg-blue-50 rounded flex items-center gap-2 text-gray-700 group"
                            >
                                <span className="text-yellow-500">📁</span>
                                <span className="flex-1 truncate">{d.name}</span>
                                <span className="text-xs text-blue-500 opacity-0 group-hover:opacity-100 transition">Open</span>
                            </button>
                        </li>
                    ))}
                    {dirs.length === 0 && (
                        <li className="text-center py-8 text-gray-400 italic">No subdirectories found</li>
                    )}
                </ul>
            )}
        </div>

        <div className="p-4 border-t bg-gray-50 rounded-b-xl flex justify-end gap-3">
          <button onClick={onCancel} className="px-4 py-2 text-gray-600 hover:bg-gray-200 rounded">Cancel</button>
          <button 
            onClick={() => onSelect(currentPath)} 
            className="px-4 py-2 bg-blue-600 text-white rounded hover:bg-blue-700 font-medium"
          >
            Select Current Directory
          </button>
        </div>
      </div>
    </div>
  );
}
